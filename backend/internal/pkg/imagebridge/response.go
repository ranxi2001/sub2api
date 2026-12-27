package imagebridge

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const maxReasonLength = 500

// NoImageError says why an upstream answered without a picture.
type NoImageError struct {
	Reason  string
	Message string
	// Text is what the model wrote instead. Only show it on a billed request,
	// otherwise an image endpoint hands out free text.
	Text string
	// Refused marks a content policy decision rather than an upstream fault.
	Refused bool
	// Unreadable marks a response that is not JSON.
	Unreadable bool
}

func (e *NoImageError) Error() string { return e.Message }

// Usage keeps the token counts that both APIs report.
type Usage struct {
	Input, Output, ImageOutput, ImageInput, Cached int64
}

// Result is one or more generated pictures. A picture without Data has a URL.
type Result struct {
	Images []ResultImage
	Usage  Usage
	Text   string
}

type ResultImage struct {
	Image
	URL           string
	RevisedPrompt string
}

// Append merges the result of another call for the same request.
func (r *Result) Append(other Result) {
	r.Images = append(r.Images, other.Images...)
	r.Usage.Input += other.Usage.Input
	r.Usage.Output += other.Usage.Output
	r.Usage.ImageOutput += other.Usage.ImageOutput
	r.Usage.ImageInput += other.Usage.ImageInput
	r.Usage.Cached += other.Usage.Cached
}

// ParseGeminiResponse reads a complete generateContent response.
func ParseGeminiResponse(body []byte) (Result, error) {
	var result Result
	if !gjson.ValidBytes(body) {
		return result, &NoImageError{Unreadable: true, Message: "The upstream returned an unreadable response"}
	}
	root := gjson.ParseBytes(body)
	if inner := root.Get("response"); inner.IsObject() && !root.Get("candidates").Exists() {
		root = inner // Code Assist wraps the response.
	}
	meta := first(root, "usageMetadata", "usage_metadata")
	result.Usage = Usage{
		Input: first(meta, "promptTokenCount", "prompt_token_count").Int(),
		Output: first(meta, "candidatesTokenCount", "candidates_token_count").Int() +
			first(meta, "thoughtsTokenCount", "thoughts_token_count").Int(),
		Cached:      first(meta, "cachedContentTokenCount", "cached_content_token_count").Int(),
		ImageInput:  imageTokens(first(meta, "promptTokensDetails", "prompt_tokens_details")),
		ImageOutput: imageTokens(first(meta, "candidatesTokensDetails", "candidates_tokens_details")),
	}
	reason := first(first(root, "promptFeedback", "prompt_feedback"), "blockReason", "block_reason").String()
	var texts []string
	for _, candidate := range first(root, "candidates").Array() {
		var raster, vector []ResultImage
		for _, part := range candidate.Get("content.parts").Array() {
			if part.Get("thought").Bool() {
				continue
			}
			if text := strings.TrimSpace(part.Get("text").String()); text != "" {
				texts = append(texts, text)
			}
			image, ok := geminiResultImage(part)
			if !ok {
				continue
			}
			if strings.HasPrefix(image.MIMEType, "image/svg") {
				vector = append(vector, image)
			} else {
				raster = append(raster, image)
			}
		}
		// A vector answer can come with a flat preview of the same picture.
		if len(raster) == 0 {
			raster = vector
		}
		result.Images = append(result.Images, raster...)
		if reason == "" {
			reason = first(candidate, "finishReason", "finish_reason").String()
		}
	}
	result.Text = truncate(strings.Join(texts, "\n"))
	if len(result.Images) == 0 {
		return result, noImage(reason, result.Text)
	}
	return result, nil
}

func geminiResultImage(part gjson.Result) (ResultImage, bool) {
	if inline := first(part, "inlineData", "inline_data"); inline.Exists() {
		mimeType := strings.ToLower(first(inline, "mimeType", "mime_type").String())
		data := inline.Get("data").String()
		if data == "" || (mimeType != "" && !strings.HasPrefix(mimeType, "image/")) {
			return ResultImage{}, false
		}
		if strings.HasPrefix(mimeType, "image/svg") {
			return ResultImage{Image: Image{MIMEType: mimeType, Data: data}}, true
		}
		return ResultImage{Image: Image{MIMEType: imageMIME(mimeType, data), Data: data}}, true
	}
	if file := first(part, "fileData", "file_data"); file.Exists() {
		mimeType := strings.ToLower(first(file, "mimeType", "mime_type").String())
		uri := first(file, "fileUri", "file_uri").String()
		if uri != "" && (mimeType == "" || strings.HasPrefix(mimeType, "image/")) {
			return ResultImage{Image: Image{MIMEType: mimeType}, URL: uri}, true
		}
	}
	return ResultImage{}, false
}

func imageTokens(details gjson.Result) (total int64) {
	for _, item := range details.Array() {
		if strings.EqualFold(item.Get("modality").String(), "IMAGE") {
			total += first(item, "tokenCount", "token_count").Int()
		}
	}
	return total
}

func noImage(reason, text string) *NoImageError {
	out := &NoImageError{Reason: strings.ToUpper(strings.TrimSpace(reason)), Text: text}
	switch out.Reason {
	case "SAFETY", "IMAGE_SAFETY", "PROHIBITED_CONTENT", "IMAGE_PROHIBITED_CONTENT", "BLOCKLIST", "SPII", "RECITATION", "IMAGE_RECITATION":
		out.Refused = true
	}
	switch {
	case out.Refused:
		out.Message = "The request was rejected by the upstream content policy (" + out.Reason + ")"
	case out.Reason != "" && out.Reason != "STOP":
		out.Message = "No image was generated (" + out.Reason + ")"
	default:
		out.Message = "No image was generated. Describe the picture you want and try again."
	}
	return out
}

func truncate(value string) string {
	if utf8.RuneCountInString(value) <= maxReasonLength {
		return value
	}
	return string([]rune(value)[:maxReasonLength]) + "…"
}

// OpenAIJSON writes an Images response. asURL returns data URLs to clients that
// asked for response_format=url, because Gemini never hosts the pictures.
func (r Result) OpenAIJSON(created int64, asURL bool) ([]byte, error) {
	type item struct {
		B64JSON       string `json:"b64_json,omitempty"`
		URL           string `json:"url,omitempty"`
		RevisedPrompt string `json:"revised_prompt,omitempty"`
	}
	data := make([]item, 0, len(r.Images))
	for _, image := range r.Images {
		switch {
		case image.Data == "":
			data = append(data, item{URL: image.URL, RevisedPrompt: image.RevisedPrompt})
		case asURL:
			data = append(data, item{URL: "data:" + image.MIMEType + ";base64," + image.Data, RevisedPrompt: image.RevisedPrompt})
		default:
			data = append(data, item{B64JSON: image.Data, RevisedPrompt: image.RevisedPrompt})
		}
	}
	payload := map[string]any{"created": created, "data": data, "usage": r.Usage.openAI()}
	if len(r.Images) > 0 {
		if format, ok := strings.CutPrefix(r.Images[0].MIMEType, "image/"); ok {
			payload["output_format"] = strings.TrimSuffix(format, "+xml")
		}
	}
	return json.Marshal(payload)
}

func (u Usage) openAI() map[string]any {
	return map[string]any{
		"input_tokens": u.Input, "output_tokens": u.Output, "total_tokens": u.Input + u.Output,
		"input_tokens_details": map[string]int64{
			"text_tokens": max(0, u.Input-u.ImageInput), "image_tokens": u.ImageInput, "cached_tokens": u.Cached,
		},
		"output_tokens_details": map[string]int64{
			"image_tokens": u.ImageOutput, "text_tokens": max(0, u.Output-u.ImageOutput),
		},
	}
}

// OpenAIEvents writes the streamed form of an Images response. Gemini has no
// partial frames, so each picture arrives in its completed event.
func (r Result) OpenAIEvents(created int64, edit bool) ([]byte, error) {
	kind := "image_generation.completed"
	if edit {
		kind = "image_edit.completed"
	}
	var out strings.Builder
	for i, image := range r.Images {
		event := map[string]any{"type": kind, "created_at": created}
		if image.Data != "" {
			event["b64_json"] = image.Data
		} else {
			event["url"] = image.URL
		}
		if format, ok := strings.CutPrefix(image.MIMEType, "image/"); ok {
			event["output_format"] = strings.TrimSuffix(format, "+xml")
		}
		if i == len(r.Images)-1 {
			event["usage"] = r.Usage.openAI()
		}
		encoded, err := json.Marshal(event)
		if err != nil {
			return nil, err
		}
		out.WriteString("event: " + kind + "\ndata: ")
		out.Write(encoded)
		out.WriteString("\n\n")
	}
	return []byte(out.String()), nil
}

// ParseOpenAIResponse reads a complete Images response.
func ParseOpenAIResponse(body []byte) (Result, error) {
	var result Result
	if !gjson.ValidBytes(body) {
		return result, &NoImageError{Unreadable: true, Message: "The upstream returned an unreadable response"}
	}
	root := gjson.ParseBytes(body)
	usage := root.Get("usage")
	result.Usage = Usage{
		Input:       first(usage, "input_tokens", "prompt_tokens").Int(),
		Output:      first(usage, "output_tokens", "completion_tokens").Int(),
		ImageInput:  usage.Get("input_tokens_details.image_tokens").Int(),
		ImageOutput: usage.Get("output_tokens_details.image_tokens").Int(),
		Cached:      usage.Get("input_tokens_details.cached_tokens").Int(),
	}
	// Images models bill all output as image tokens unless they say otherwise.
	if result.Usage.ImageOutput == 0 && !usage.Get("output_tokens_details").Exists() {
		result.Usage.ImageOutput = result.Usage.Output
	}
	declared := ""
	if format := root.Get("output_format").String(); format != "" {
		declared = "image/" + strings.ToLower(format)
	}
	for _, entry := range root.Get("data").Array() {
		revised := entry.Get("revised_prompt").String()
		if data := strings.TrimSpace(entry.Get("b64_json").String()); data != "" {
			if image, ok := ParseDataURL(data); ok {
				result.Images = append(result.Images, ResultImage{Image: image, RevisedPrompt: revised})
			} else {
				result.Images = append(result.Images, ResultImage{Image: Image{MIMEType: imageMIME(declared, data), Data: data}, RevisedPrompt: revised})
			}
			continue
		}
		link := strings.TrimSpace(entry.Get("url").String())
		if image, ok := ParseDataURL(link); ok {
			result.Images = append(result.Images, ResultImage{Image: image, RevisedPrompt: revised})
		} else if link != "" {
			result.Images = append(result.Images, ResultImage{Image: Image{MIMEType: declared}, URL: link, RevisedPrompt: revised})
		}
	}
	if len(result.Images) == 0 {
		return result, noImage("", "")
	}
	return result, nil
}

// GeminiJSON writes a generateContent response with one candidate per picture.
func (r Result) GeminiJSON(model string) ([]byte, error) {
	candidates := make([]any, 0, len(r.Images))
	for i, image := range r.Images {
		part := map[string]any{"inlineData": map[string]string{"mimeType": image.MIMEType, "data": image.Data}}
		if image.Data == "" {
			mimeType := image.MIMEType
			if mimeType == "" {
				mimeType = defaultImageMIME
			}
			part = map[string]any{"fileData": map[string]string{"mimeType": mimeType, "fileUri": image.URL}}
		}
		candidates = append(candidates, map[string]any{
			"index": i, "finishReason": "STOP",
			"content": map[string]any{"role": "model", "parts": []any{part}},
		})
	}
	details := func(image, total int64) []any {
		out := []any{}
		if text := total - image; text > 0 {
			out = append(out, map[string]any{"modality": "TEXT", "tokenCount": text})
		}
		if image > 0 {
			out = append(out, map[string]any{"modality": "IMAGE", "tokenCount": image})
		}
		return out
	}
	usage := map[string]any{
		"promptTokenCount": r.Usage.Input, "candidatesTokenCount": r.Usage.Output,
		"totalTokenCount":     r.Usage.Input + r.Usage.Output,
		"promptTokensDetails": details(r.Usage.ImageInput, r.Usage.Input), "candidatesTokensDetails": details(r.Usage.ImageOutput, r.Usage.Output),
	}
	if r.Usage.Cached > 0 {
		usage["cachedContentTokenCount"] = r.Usage.Cached
	}
	return json.Marshal(map[string]any{"candidates": candidates, "usageMetadata": usage, "modelVersion": model})
}
