package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"image"
	"net/url"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/semaphore"
)

func (s *OpenAIGatewayService) normalizedImageItem(ctx context.Context, account *Account, item gjson.Result, parsed *OpenAIImagesRequest) string {
	if !item.IsObject() || !uniqueImageFields(item) || item.Get("error").Type != gjson.Null ||
		!completedImagesStatus(item) || isPartialOpenAIImageOutputItem(item, item.Get("type").String()) {
		return ""
	}
	link, encoded := item.Get("url"), item.Get("b64_json")
	rawURL := strings.TrimSpace(link.Str)
	svg := strings.EqualFold(parsed.OutputFormat, "svg") || parsed.SVG != nil
	if parsed.ResponseFormat == "url" {
		// An explicit URL request must never trigger a server-side download.
		if strings.HasPrefix(rawURL, "data:") {
			if _, ok := validImageBase64(ctx, rawURL, svg); ok {
				return item.Raw
			}
		} else if u, err := url.Parse(rawURL); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" {
			return item.Raw
		}
		return ""
	}

	payload := encoded.Str
	if strings.TrimSpace(payload) == "" && rawURL != "" {
		if strings.HasPrefix(rawURL, "data:") {
			payload = rawURL
		} else if svg {
			return ""
		} else {
			// Reuse existing public-host, redirect, proxy and byte limits.
			var err error
			payload, err = s.fetchOpenAIImageURLBase64(ctx, account, rawURL)
			if err != nil {
				return ""
			}
		}
	}
	canonical, ok := validImageBase64(ctx, payload, svg)
	if !ok {
		return ""
	}
	if canonical == encoded.Str {
		return item.Raw
	}
	out, err := sjson.Set(item.Raw, "b64_json", canonical)
	if err != nil {
		return ""
	}
	return out
}

// A signature or a decodable header alone does not catch truncated images.
// Limit compressed bytes, dimensions and concurrent pixel allocations first.
const maxValidationSide = 8192

var imageValidationPixels = semaphore.NewWeighted(maxValidationSide * maxValidationSide)

func validImageBase64(ctx context.Context, payload string, svg bool) (string, bool) {
	payload = strings.TrimSpace(payload)
	if strings.HasPrefix(payload, "data:") {
		header, raw, ok := strings.Cut(payload, ",")
		if !ok || !strings.HasSuffix(strings.ToLower(header), ";base64") {
			return "", false
		}
		payload = raw
	}
	if len(payload) == 0 || len(payload) > base64.StdEncoding.EncodedLen(openAIImageMaxDownloadBytes) {
		return "", false
	}
	if !strings.Contains(payload, "=") && len(payload)%4 != 0 {
		payload += strings.Repeat("=", 4-len(payload)%4)
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil || len(raw) > openAIImageMaxDownloadBytes {
		return "", false
	}
	if strings.ContainsAny(payload, "\r\n") {
		payload = base64.StdEncoding.EncodeToString(raw)
	}
	if svg {
		// Only explicit SVG requests accept XML. Never fetch remote XML or
		// expand the existing public image download allowlist.
		var document struct {
			XMLName xml.Name `xml:"svg"`
		}
		return payload, xml.Unmarshal(raw, &document) == nil
	}
	if !isBackfillImageContent(raw) {
		return "", false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxValidationSide || cfg.Height > maxValidationSide {
		return "", false
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if imageValidationPixels.Acquire(ctx, pixels) != nil {
		return "", false
	}
	defer imageValidationPixels.Release(pixels)
	if _, _, err = image.Decode(bytes.NewReader(raw)); err != nil {
		return "", false
	}
	return payload, true
}
