// Package imagebridge converts image generation requests and responses between
// the OpenAI Images API and the Gemini generateContent API. It performs no I/O.
package imagebridge

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// aspectRatios lists the ratios Gemini image models accept in imageConfig.
var aspectRatios = []struct {
	name string
	w, h int
}{
	{"1:1", 1, 1}, {"3:2", 3, 2}, {"2:3", 2, 3}, {"4:3", 4, 3}, {"3:4", 3, 4},
	{"5:4", 5, 4}, {"4:5", 4, 5}, {"16:9", 16, 9}, {"9:16", 9, 16}, {"21:9", 21, 9},
	{"4:1", 4, 1}, {"1:4", 1, 4}, {"8:1", 8, 1}, {"1:8", 1, 8},
}

const (
	megapixel = 1024 * 1024
	// Gemini's 1K, 2K and 4K outputs hold about 1, 4 and 16 megapixels. The
	// limits sit between them, so 1792x1024 stays 1K and 3840x2160 becomes 4K.
	max1KPixels = 2 * megapixel
	max2KPixels = 7.5 * megapixel
	// Longest edge accepted by the GPT image models with free sizes.
	maxOpenAIEdge = 3840
)

// ParseSize reads an OpenAI size. It also accepts a ratio ("16:9") and a
// resolution ("2K"), which many Images clients send for Gemini models.
func ParseSize(size string) (aspectRatio, resolution string, err error) {
	size = strings.ToLower(strings.TrimSpace(size))
	if size == "" || size == "auto" {
		return "", "", nil
	}
	if value, ok := normalizeResolution(size); ok {
		return "", value, nil
	}
	if strings.Contains(size, ":") {
		w, h, ok := parsePair(size, ":")
		if !ok {
			return "", "", fmt.Errorf("invalid size %q", size)
		}
		return nearestAspectRatio(w, h), "", nil
	}
	w, h, ok := parsePair(size, "x")
	if !ok {
		return "", "", fmt.Errorf("invalid size %q: use WIDTHxHEIGHT, a ratio such as 16:9, or 1K, 2K or 4K", size)
	}
	switch pixels := float64(w) * float64(h); {
	case pixels < max1KPixels:
		resolution = "1K"
	case pixels < max2KPixels:
		resolution = "2K"
	default:
		resolution = "4K"
	}
	return nearestAspectRatio(w, h), resolution, nil
}

func normalizeResolution(value string) (string, bool) {
	switch value = strings.ToUpper(strings.TrimSpace(value)); value {
	case "512", "1K", "2K", "4K", "8K":
		return value, true
	}
	return "", false
}

func parsePair(value, separator string) (int, int, bool) {
	left, right, ok := strings.Cut(value, separator)
	if !ok {
		return 0, 0, false
	}
	w, errW := strconv.Atoi(strings.TrimSpace(left))
	h, errH := strconv.Atoi(strings.TrimSpace(right))
	if errW != nil || errH != nil || w <= 0 || h <= 0 || w > 1<<16 || h > 1<<16 {
		return 0, 0, false
	}
	return w, h, true
}

// nearestAspectRatio compares ratios on a log scale, so 2:1 and 1:2 are the
// same distance from a square.
func nearestAspectRatio(w, h int) string {
	target := math.Log(float64(w) / float64(h))
	best, distance := "1:1", math.Inf(1)
	for _, ratio := range aspectRatios {
		if d := math.Abs(target - math.Log(float64(ratio.w)/float64(ratio.h))); d < distance {
			best, distance = ratio.name, d
		}
	}
	return best
}

// openAISize picks the Images size for a Gemini imageConfig. An empty result
// leaves the choice to the upstream model.
func openAISize(model, aspectRatio, resolution string) string {
	aspectRatio = strings.TrimSpace(aspectRatio)
	resolution, _ = normalizeResolution(resolution)
	if aspectRatio == "" && resolution == "" {
		return ""
	}
	w, h := 1, 1
	if aspectRatio != "" {
		var ok bool
		if w, h, ok = parsePair(aspectRatio, ":"); !ok {
			return ""
		}
	}
	model = strings.ToLower(strings.TrimSpace(model))
	if strings.HasPrefix(model, "gpt-image-1") {
		// This family only takes three sizes.
		switch {
		case w > h:
			return "1536x1024"
		case w < h:
			return "1024x1536"
		default:
			return "1024x1024"
		}
	}
	scale := 1.0
	switch resolution {
	case "512":
		scale = 0.5
	case "2K":
		scale = 2
	case "4K", "8K":
		scale = 4
	}
	if scale == 1 {
		// The sizes every Images client and upstream knows.
		switch {
		case w == h:
			return "1024x1024"
		case w*2 == h*3:
			return "1536x1024"
		case w*3 == h*2:
			return "1024x1536"
		}
	}
	ratio := float64(w) / float64(h)
	width := 1024 * scale * math.Sqrt(ratio)
	height := width / ratio
	if edge := math.Max(width, height); edge > maxOpenAIEdge {
		width, height = width*maxOpenAIEdge/edge, height*maxOpenAIEdge/edge
	}
	return fmt.Sprintf("%dx%d", roundTo16(width), roundTo16(height))
}

func roundTo16(value float64) int {
	return max(16, int(math.Round(value/16))*16)
}
