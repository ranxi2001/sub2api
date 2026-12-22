package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func responsesHistoryTestImage(t *testing.T, format string) []byte {
	t.Helper()
	bounds := image.Rect(0, 0, 1536, 768)
	if format == "jpeg" {
		bounds = image.Rect(0, 0, 511, 1536)
	}
	img := image.NewNRGBA(bounds)
	draw.Draw(img, image.Rect(0, 0, bounds.Dx()/2, bounds.Dy()),
		image.NewUniform(color.NRGBA{R: 255, A: 128}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if format == "jpeg" {
		require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}))
	} else {
		require.NoError(t, png.Encode(&buf, img))
	}
	return buf.Bytes()
}

func responsesHistoryTestURL(format string, raw []byte) string {
	return "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestResponsesHistoryThumbnail(t *testing.T) {
	for _, tc := range []struct {
		format string
		want   image.Point
	}{
		{"png", image.Pt(768, 384)},
		{"jpeg", image.Pt(256, 768)},
	} {
		t.Run(tc.format, func(t *testing.T) {
			input := responsesHistoryTestURL(tc.format, responsesHistoryTestImage(t, tc.format))
			got, ok := new(historyImageDecoder).thumbnail(context.Background(), input)
			require.True(t, ok)
			require.Less(t, len(got), len(input))
			header, payload, found := strings.Cut(got, ",")
			require.True(t, found)
			require.Equal(t, "data:image/"+tc.format+";base64", header)
			raw, err := base64.StdEncoding.Strict().DecodeString(payload)
			require.NoError(t, err)
			img, format, err := image.Decode(bytes.NewReader(raw))
			require.NoError(t, err)
			require.Equal(t, tc.format, format)
			require.Equal(t, tc.want, img.Bounds().Size())
			if format == "png" {
				_, _, _, alpha := img.At(100, 100).RGBA()
				require.InDelta(t, 128*257, alpha, 257)
				_, _, _, alpha = img.At(700, 100).RGBA()
				require.Zero(t, alpha)
			}
			_, ok = new(historyImageDecoder).thumbnail(context.Background(), got)
			require.False(t, ok, "do not re-encode an existing preview")
		})
	}
}

func TestResponsesHistoryThumbnailSize(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		want image.Point
	}{
		{0, 2048, image.Point{}},
		{768, 768, image.Point{}},
		{769, 385, image.Pt(768, 384)},
		{1, 8192, image.Pt(1, 768)},
		{8193, 1, image.Point{}},
		{4000, 4000, image.Pt(768, 768)},
		{4001, 4000, image.Point{}},
		{1<<31 - 1, 1<<31 - 1, image.Point{}},
	} {
		got, ok := responsesHistoryThumbnailSize(tc.w, tc.h)
		require.Equal(t, tc.want != (image.Point{}), ok, "%dx%d", tc.w, tc.h)
		require.Equal(t, tc.want, got, "%dx%d", tc.w, tc.h)
	}
}

func TestResponsesHistoryThumbnailSkipsUnsafeInputs(t *testing.T) {
	p := responsesHistoryTestImage(t, "png")
	j := responsesHistoryTestImage(t, "jpeg")
	// Little-endian TIFF with orientation 6 (rotate 90 degrees clockwise).
	tiff := []byte("II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	app1 := append([]byte("\xff\xe1\x00\x22Exif\x00\x00"), tiff...)
	oriented := bytes.Join([][]byte{j[:2], app1, j[2:]}, nil)
	withChunk := func(name string, data []byte, at int) string {
		chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		chunk = append(chunk, name...)
		chunk = append(chunk, data...)
		chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
		return responsesHistoryTestURL("png", bytes.Join([][]byte{p[:at], chunk, p[at:]}, nil))
	}
	badCRC := bytes.Clone(p)
	badCRC[len(badCRC)-1] ^= 1
	badLength := bytes.Clone(p)
	binary.BigEndian.PutUint32(badLength[33:], 0xffffffff)

	for name, input := range map[string]string{
		"not a data URL":    "https://example.invalid/image.png",
		"not base64":        "data:image/png,abc",
		"invalid base64":    "data:image/png;base64,!!!!",
		"empty":             "data:image/jpeg;base64,",
		"not an image":      responsesHistoryTestURL("png", []byte("not a PNG")),
		"unsupported MIME":  responsesHistoryTestURL("webp", p),
		"wrong MIME":        responsesHistoryTestURL("jpeg", p),
		"truncated JPEG":    responsesHistoryTestURL("jpeg", j[:len(j)-2]),
		"concatenated JPEG": responsesHistoryTestURL("jpeg", bytes.Repeat(j, 2)),
		"EXIF JPEG":         responsesHistoryTestURL("jpeg", oriented),
		"APNG":              withChunk("acTL", []byte{0, 0, 0, 1, 0, 0, 0, 0}, 33),
		"EXIF after IDAT":   withChunk("eXIf", tiff, len(p)-12),
		"truncated PNG":     responsesHistoryTestURL("png", p[:len(p)-4]),
		"bad PNG CRC":       responsesHistoryTestURL("png", badCRC),
		"bad chunk length":  responsesHistoryTestURL("png", badLength),
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := new(historyImageDecoder).thumbnail(context.Background(), input)
			require.False(t, ok)
			require.Empty(t, got)
		})
	}
}

func TestResponsesHistoryThumbnailByteLimit(t *testing.T) {
	// Pad an otherwise eligible image to one byte over the decoded limit
	// with a valid private ancillary chunk immediately before IEND.
	p := responsesHistoryTestImage(t, "png")
	raw := make([]byte, (12<<20)+1)
	copy(raw, p[:len(p)-12])
	chunk := raw[len(p)-12 : len(raw)-12]
	binary.BigEndian.PutUint32(chunk, uint32(len(chunk)-12))
	copy(chunk[4:], "paDd")
	binary.BigEndian.PutUint32(chunk[len(chunk)-4:], crc32.ChecksumIEEE(chunk[4:len(chunk)-4]))
	copy(raw[len(raw)-12:], p[len(p)-12:])

	var url strings.Builder
	const prefix = "data:image/png;base64,"
	url.Grow(len(prefix) + base64.StdEncoding.EncodedLen(len(raw)))
	_, err := url.WriteString(prefix)
	require.NoError(t, err)
	enc := base64.NewEncoder(base64.StdEncoding, &url)
	_, err = enc.Write(raw)
	require.NoError(t, err)
	require.NoError(t, enc.Close())
	got, ok := new(historyImageDecoder).thumbnail(context.Background(), url.String())
	require.False(t, ok)
	require.Empty(t, got)
}

func TestResponsesHistoryThumbnailNoSavings(t *testing.T) {
	// A flat grayscale PNG is smaller than an almost equally sized RGB preview.
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, 769, 128))))
	got, ok := new(historyImageDecoder).thumbnail(context.Background(), responsesHistoryTestURL("png", buf.Bytes()))
	require.False(t, ok)
	require.Empty(t, got)
}

func TestResponsesHistoryThumbnailCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, ok := new(historyImageDecoder).thumbnail(ctx, responsesHistoryTestURL("png", responsesHistoryTestImage(t, "png")))
	require.False(t, ok)
	require.Empty(t, got)
}
