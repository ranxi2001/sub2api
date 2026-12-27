package imagebridge

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/textproto"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	GenerationsPath = "/v1/images/generations"
	EditsPath       = "/v1/images/edits"

	defaultImageMIME = "image/png"
)

// Image is one inline picture. Data is standard base64 without a data URL prefix.
type Image struct {
	MIMEType string
	Data     string
}

// Request holds what both APIs can express.
type Request struct {
	Model       string
	Prompt      string
	Images      []Image
	N           int
	AspectRatio string
	Resolution  string
}

// NewImage accepts raw bytes and detects the type when the caller has none.
func NewImage(mimeType string, data []byte) Image {
	encoded := base64.StdEncoding.EncodeToString(data)
	return Image{MIMEType: imageMIME(mimeType, encoded), Data: encoded}
}

// ParseDataURL reads a base64 data URL.
func ParseDataURL(value string) (Image, bool) {
	value = strings.TrimSpace(value)
	if len(value) < 5 || !strings.EqualFold(value[:5], "data:") {
		return Image{}, false
	}
	header, payload, ok := strings.Cut(value[5:], ",")
	if !ok || !strings.Contains(strings.ToLower(header), "base64") {
		return Image{}, false
	}
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return Image{}, false
	}
	mimeType, _, _ := strings.Cut(header, ";")
	return Image{MIMEType: imageMIME(mimeType, payload), Data: payload}, true
}

func imageMIME(declared, encoded string) string {
	switch {
	case strings.HasPrefix(encoded, "iVBORw0KGgo"):
		return "image/png"
	case strings.HasPrefix(encoded, "/9j/"):
		return "image/jpeg"
	case strings.HasPrefix(encoded, "UklGR"):
		return "image/webp"
	case strings.HasPrefix(encoded, "R0lGOD"):
		return "image/gif"
	}
	declared = strings.ToLower(strings.TrimSpace(declared))
	if strings.HasPrefix(declared, "image/") {
		return declared
	}
	return defaultImageMIME
}

// SupportsResolution reports whether a Gemini image model takes imageSize.
// Gemini 2.x image models have one output size and reject the field.
func SupportsResolution(model string) bool {
	model = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(model), "models/"))
	return !strings.HasPrefix(model, "gemini-2")
}

// GeminiBody builds one generateContent body. Gemini image models return one
// picture per call, so N is the caller's job.
func (r Request) GeminiBody() ([]byte, error) {
	prompt := strings.TrimSpace(r.Prompt)
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}
	type inlineData struct {
		MIMEType string `json:"mimeType"`
		Data     string `json:"data"`
	}
	type part struct {
		Text       string      `json:"text,omitempty"`
		InlineData *inlineData `json:"inlineData,omitempty"`
	}
	parts := make([]part, 0, len(r.Images)+1)
	for _, image := range r.Images {
		parts = append(parts, part{InlineData: &inlineData{MIMEType: image.MIMEType, Data: image.Data}})
	}
	parts = append(parts, part{Text: prompt})
	config := map[string]any{"responseModalities": []string{"TEXT", "IMAGE"}}
	imageConfig := map[string]string{}
	if r.AspectRatio != "" {
		imageConfig["aspectRatio"] = r.AspectRatio
	}
	if r.Resolution != "" && SupportsResolution(r.Model) {
		imageConfig["imageSize"] = r.Resolution
	}
	if len(imageConfig) > 0 {
		config["imageConfig"] = imageConfig
	}
	return json.Marshal(map[string]any{
		"contents":         []any{map[string]any{"role": "user", "parts": parts}},
		"generationConfig": config,
	})
}

// ParseGemini reads a generateContent body as an image request. In a multi-turn
// chat the last user turn is the instruction. If it carries no picture, the
// pictures of the turn before it are what the user wants to change.
func ParseGemini(model string, body []byte) (Request, error) {
	request := Request{Model: strings.TrimPrefix(strings.TrimSpace(model), "models/"), N: 1}
	if !gjson.ValidBytes(body) {
		return request, errors.New("failed to parse request body")
	}
	root := gjson.ParseBytes(body)
	contents := first(root, "contents").Array()
	if first(root, "contents").IsObject() {
		contents = []gjson.Result{first(root, "contents")}
	}
	last := -1
	for i, content := range contents {
		if role := content.Get("role").String(); role == "" || role == "user" {
			last = i
		}
	}
	if last < 0 {
		return request, errors.New("contents must include a user message")
	}
	texts, images, err := geminiParts(contents[last])
	if err != nil {
		return request, err
	}
	for i := last - 1; i >= 0 && len(images) == 0; i-- {
		if _, images, err = geminiParts(contents[i]); err != nil {
			return request, err
		}
	}
	system, _, err := geminiParts(first(root, "systemInstruction", "system_instruction"))
	if err != nil {
		return request, err
	}
	request.Prompt = strings.TrimSpace(strings.Join(append(system, texts...), "\n\n"))
	if request.Prompt == "" {
		return request, errors.New("a text prompt is required to generate an image")
	}
	request.Images = images

	config := first(root, "generationConfig", "generation_config")
	if n := first(config, "candidateCount", "candidate_count").Int(); n > 0 {
		request.N = int(n)
	}
	imageConfig := first(config, "imageConfig", "image_config")
	request.AspectRatio = strings.TrimSpace(first(imageConfig, "aspectRatio", "aspect_ratio").String())
	if request.AspectRatio != "" {
		if _, _, ok := parsePair(request.AspectRatio, ":"); !ok {
			return request, fmt.Errorf("invalid aspectRatio %q", request.AspectRatio)
		}
	}
	if size := first(imageConfig, "imageSize", "image_size").String(); size != "" {
		resolution, ok := normalizeResolution(size)
		if !ok {
			return request, fmt.Errorf("invalid imageSize %q", size)
		}
		request.Resolution = resolution
	}
	return request, nil
}

func geminiParts(content gjson.Result) (texts []string, images []Image, err error) {
	for _, part := range content.Get("parts").Array() {
		if part.Get("thought").Bool() {
			continue
		}
		if text := strings.TrimSpace(part.Get("text").String()); text != "" {
			texts = append(texts, text)
		}
		if first(part, "fileData", "file_data").Exists() {
			return nil, nil, errors.New("fileData is not supported here: send the image as inlineData")
		}
		inline := first(part, "inlineData", "inline_data")
		if !inline.Exists() {
			continue
		}
		mimeType := strings.ToLower(first(inline, "mimeType", "mime_type").String())
		if mimeType != "" && !strings.HasPrefix(mimeType, "image/") {
			return nil, nil, errors.New("only image input is supported for image generation")
		}
		data := strings.TrimSpace(inline.Get("data").String())
		if data == "" {
			return nil, nil, errors.New("inlineData.data is required")
		}
		images = append(images, Image{MIMEType: imageMIME(mimeType, data), Data: data})
	}
	return texts, images, nil
}

// OpenAIBody builds the Images request. Edits use a multipart form because
// every Images upstream accepts it, while JSON references are optional.
func (r Request) OpenAIBody() (path, contentType string, body []byte, err error) {
	if strings.TrimSpace(r.Prompt) == "" {
		return "", "", nil, errors.New("prompt is required")
	}
	count := max(1, r.N)
	size := openAISize(r.Model, r.AspectRatio, r.Resolution)
	if len(r.Images) == 0 {
		payload := map[string]any{"model": r.Model, "prompt": r.Prompt, "n": count}
		if size != "" {
			payload["size"] = size
		}
		body, err = json.Marshal(payload)
		return GenerationsPath, "application/json", body, err
	}
	var buffer bytes.Buffer
	form := multipart.NewWriter(&buffer)
	fields := [][2]string{{"model", r.Model}, {"prompt", r.Prompt}, {"n", fmt.Sprint(count)}, {"size", size}}
	for _, field := range fields {
		if field[1] == "" {
			continue
		}
		if err = form.WriteField(field[0], field[1]); err != nil {
			return "", "", nil, err
		}
	}
	name := "image"
	if len(r.Images) > 1 {
		name = "image[]"
	}
	for i, image := range r.Images {
		data, decodeErr := base64.StdEncoding.DecodeString(image.Data)
		if decodeErr != nil {
			if data, decodeErr = base64.RawStdEncoding.DecodeString(image.Data); decodeErr != nil {
				return "", "", nil, errors.New("input image is not valid base64")
			}
		}
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="image-%d.%s"`, name, i+1, extension(image.MIMEType)))
		header.Set("Content-Type", image.MIMEType)
		file, createErr := form.CreatePart(header)
		if createErr != nil {
			return "", "", nil, createErr
		}
		if _, err = file.Write(data); err != nil {
			return "", "", nil, err
		}
	}
	if err = form.Close(); err != nil {
		return "", "", nil, err
	}
	return EditsPath, form.FormDataContentType(), buffer.Bytes(), nil
}

func extension(mimeType string) string {
	switch mimeType {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	default:
		return "png"
	}
}

func first(value gjson.Result, keys ...string) gjson.Result {
	for _, key := range keys {
		if found := value.Get(key); found.Exists() && found.Type != gjson.Null {
			return found
		}
	}
	return gjson.Result{}
}
