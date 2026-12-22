package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"golang.org/x/image/draw"
)

const historyImageMaxBytes = 12 << 20

type historyImageDecoder struct {
	pixels int
	err    error
}

// Each decoder is local to one request. Reserve scratch space separately
// from the final compacted request, which lives until the handler returns.
func (d *historyImageDecoder) thumbnail(ctx context.Context, dataURL string) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	header, payload, ok := strings.Cut(dataURL, ",")
	if !ok || len(payload) == 0 || len(payload) > base64.StdEncoding.EncodedLen(historyImageMaxBytes) {
		return "", false
	}

	// Use only the declared codec, not the process-wide image format registry.
	isJPEG := strings.EqualFold(header, "data:image/jpeg;base64")
	decodeConfig, decode := png.DecodeConfig, png.Decode
	if isJPEG {
		decodeConfig, decode = jpeg.DecodeConfig, jpeg.Decode
	} else if !strings.EqualFold(header, "data:image/png;base64") {
		return "", false
	}
	scratch, release := httputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	if d.err = httputil.ReserveRequestBodyMemory(scratch, int64(base64.StdEncoding.DecodedLen(len(payload)))); d.err != nil {
		return "", false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil || len(raw) > historyImageMaxBytes || ctx.Err() != nil {
		return "", false
	}
	cfg, err := decodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", false
	}
	size, ok := responsesHistoryThumbnailSize(cfg.Width, cfg.Height)
	if !ok {
		return "", false
	}
	if isJPEG {
		// APP1 can carry EXIF/XMP orientation. A literal FF in entropy data
		// is escaped, so conservatively reject any APP1 or embedded JPEG.
		if cfg.ColorModel == color.CMYKModel || bytes.Contains(raw, []byte("\xff\xe1")) ||
			bytes.Index(raw, []byte("\xff\xd9")) != len(raw)-2 {
			return "", false
		}
	} else if !responsesHistoryStaticPNG(raw) {
		return "", false
	}

	// Bound cumulative work even if decoding fails after a valid header.
	const maxRequestPixels = 64_000_000
	pixels := cfg.Width * cfg.Height
	if pixels > maxRequestPixels-d.pixels {
		return "", false
	}
	d.pixels += pixels
	// Allow 16-bit RGBA sources and the scaled RGBA, encoder and output buffers.
	if d.err = httputil.ReserveRequestBodyMemory(scratch, int64(pixels)*8+int64(size.X*size.Y)*16+(1<<20)); d.err != nil {
		return "", false
	}
	src, err := decode(responsesHistoryImageReader{ctx, bytes.NewReader(raw)})
	if err != nil || ctx.Err() != nil {
		return "", false
	}
	dst := image.NewRGBA(image.Rectangle{Max: size})
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	if ctx.Err() != nil {
		return "", false
	}

	var buf bytes.Buffer
	if isJPEG {
		err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 80})
	} else {
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		err = encoder.Encode(&buf, dst)
	}
	if err != nil || ctx.Err() != nil || buf.Len() >= len(raw) || base64.StdEncoding.EncodedLen(buf.Len()) >= len(payload) {
		return "", false
	}
	return header + "," + base64.StdEncoding.EncodeToString(buf.Bytes()), true
}

func responsesHistoryThumbnailSize(w, h int) (image.Point, bool) {
	const target, maxSide, maxPixels = 768, 8192, 16_000_000
	long := max(w, h)
	if w <= 0 || h <= 0 || long <= target || long > maxSide || w*h > maxPixels {
		return image.Point{}, false
	}
	scale := func(n int) int { return max(1, (n*target+long/2)/long) }
	return image.Pt(scale(w), scale(h)), true
}

// Called after png.DecodeConfig. Check actual chunk boundaries, not byte
// patterns inside compressed pixels. png.Decode validates the CRCs.
func responsesHistoryStaticPNG(raw []byte) bool {
	for chunks := raw[8:]; len(chunks) >= 12; {
		n := binary.BigEndian.Uint32(chunks)
		if n > uint32(len(chunks)-12) {
			return false
		}
		switch string(chunks[4:8]) {
		case "acTL", "fcTL", "fdAT", "eXIf":
			return false
		case "IEND":
			return n == 0 && len(chunks) == 12
		}
		chunks = chunks[12+n:]
	}
	return false
}

// Let cancellation interrupt the full-resolution decode between reads.
type responsesHistoryImageReader struct {
	ctx context.Context
	r   *bytes.Reader
}

func (r responsesHistoryImageReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
