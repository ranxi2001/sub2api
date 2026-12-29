package qqbot

import (
	"bytes"
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math/bits"
)

// decodePoster bounds memory use before image.Decode allocates the full raster.
func decodePoster(data []byte) (image.Image, error) {
	if len(data) == 0 || len(data) > 10<<20 {
		return nil, errors.New("poster size must be between 1 byte and 10 MiB")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if format != "jpeg" && format != "png" && format != "gif" && format != "webp" {
		return nil, errors.New("unsupported poster image format")
	}
	if config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > 40_000_000 {
		return nil, errors.New("invalid poster dimensions")
	}
	img, decodedFormat, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if decodedFormat != format {
		return nil, errors.New("poster format changed while decoding")
	}
	return img, nil
}

// posterHash creates a 64-bit difference hash after nearest-neighbor scaling.
func posterHash(data []byte) (string, error) {
	img, err := decodePoster(data)
	if err != nil {
		return "", err
	}
	b := img.Bounds()
	var hash uint64
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			left := grayAt(img, b, x, y)
			right := grayAt(img, b, x+1, y)
			hash <<= 1
			if left > right {
				hash |= 1
			}
		}
	}
	var out [8]byte
	for i := 7; i >= 0; i-- {
		out[i] = byte(hash)
		hash >>= 8
	}
	return hex.EncodeToString(out[:]), nil
}
func grayAt(img image.Image, b image.Rectangle, x, y int) uint32 {
	sx := b.Min.X + x*b.Dx()/9
	sy := b.Min.Y + y*b.Dy()/8
	r, g, bl, _ := img.At(sx, sy).RGBA()
	return (299*r + 587*g + 114*bl) / 1000
}
func hashDistance(a, b string) int {
	ab, ea := hex.DecodeString(a)
	bb, eb := hex.DecodeString(b)
	if ea != nil || eb != nil || len(ab) != 8 || len(bb) != 8 {
		return 65
	}
	var distance int
	for i := range ab {
		distance += bits.OnesCount8(ab[i] ^ bb[i])
	}
	return distance
}

// posterMatches reports whether any configured poster is within the bounded Hamming radius.
func posterMatches(hash string, posters []PosterFingerprint, distance int) bool {
	if distance < 0 {
		distance = 0
	}
	if distance > 64 {
		distance = 64
	}
	for _, poster := range posters {
		if hashDistance(hash, poster.Hash) <= distance {
			return true
		}
	}
	return false
}

// validPosterFingerprint rejects malformed hashes before they enter persisted config.
func validPosterFingerprint(poster PosterFingerprint) bool {
	decoded, err := hex.DecodeString(poster.Hash)
	return err == nil && len(decoded) == 8
}
