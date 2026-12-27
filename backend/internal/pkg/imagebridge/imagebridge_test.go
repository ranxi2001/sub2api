package imagebridge

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const png = "iVBORw0KGgoAAAANSUhEUg=="

func TestParseSize(t *testing.T) {
	for size, want := range map[string][3]string{
		"":          {"", "", ""},
		"auto":      {"", "", ""},
		"1024x1024": {"1:1", "1K", ""},
		"1536x1024": {"3:2", "1K", ""},
		"1024x1792": {"9:16", "1K", ""},
		"2048x2048": {"1:1", "2K", ""},
		"3840x2160": {"16:9", "4K", ""},
		"4096X4096": {"1:1", "4K", ""},
		"16:9":      {"16:9", "", ""},
		"2k":        {"", "2K", ""},
		"large":     {"", "", "invalid size"},
		"0x10":      {"", "", "invalid size"},
	} {
		ratio, resolution, err := ParseSize(size)
		if want[2] != "" {
			require.ErrorContains(t, err, want[2], size)
			continue
		}
		require.NoError(t, err, size)
		require.Equal(t, want[0], ratio, size)
		require.Equal(t, want[1], resolution, size)
	}
}

func TestOpenAISize(t *testing.T) {
	for _, tc := range []struct{ model, ratio, resolution, want string }{
		{"gpt-image-2", "", "", ""},
		{"gpt-image-2", "1:1", "", "1024x1024"},
		{"gpt-image-2", "3:2", "1K", "1536x1024"},
		{"gpt-image-2", "1:1", "2K", "2048x2048"},
		{"gpt-image-2", "16:9", "4K", "3840x2160"},
		{"gpt-image-1.5", "16:9", "4K", "1536x1024"},
		{"gpt-image-1", "9:16", "", "1024x1536"},
	} {
		require.Equal(t, tc.want, openAISize(tc.model, tc.ratio, tc.resolution), tc)
	}
}

func TestGeminiBody(t *testing.T) {
	request := Request{Model: "gemini-3-pro-image", Prompt: "a cat", AspectRatio: "16:9", Resolution: "2K", Images: []Image{{MIMEType: "image/png", Data: png}}}
	body, err := request.GeminiBody()
	require.NoError(t, err)
	root := gjson.ParseBytes(body)
	require.Equal(t, png, root.Get("contents.0.parts.0.inlineData.data").String())
	require.Equal(t, "a cat", root.Get("contents.0.parts.1.text").String())
	require.Equal(t, "16:9", root.Get("generationConfig.imageConfig.aspectRatio").String())
	require.Equal(t, "2K", root.Get("generationConfig.imageConfig.imageSize").String())
	require.Contains(t, root.Get("generationConfig.responseModalities").String(), "IMAGE")

	request.Model = "gemini-2.5-flash-image"
	body, err = request.GeminiBody()
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(body, "generationConfig.imageConfig.imageSize").Exists())

	_, err = Request{Prompt: " "}.GeminiBody()
	require.Error(t, err)
}

func TestParseGeminiUsesLastTurnAndPreviousImage(t *testing.T) {
	request, err := ParseGemini("models/gpt-image-2", []byte(`{
		"system_instruction":{"parts":[{"text":"Flat style"}]},
		"contents":[
			{"role":"user","parts":[{"text":"draw a cat"}]},
			{"role":"model","parts":[{"thought":true,"text":"hidden"},{"inline_data":{"mime_type":"image/png","data":"`+png+`"}}]},
			{"role":"user","parts":[{"text":"make it blue"}]}],
		"generationConfig":{"candidateCount":2,"imageConfig":{"aspectRatio":"3:2","imageSize":"2k"}}}`))
	require.NoError(t, err)
	require.Equal(t, "gpt-image-2", request.Model)
	require.Equal(t, "Flat style\n\nmake it blue", request.Prompt)
	require.Equal(t, []Image{{MIMEType: "image/png", Data: png}}, request.Images)
	require.Equal(t, 2, request.N)
	require.Equal(t, "3:2", request.AspectRatio)
	require.Equal(t, "2K", request.Resolution)
}

func TestParseGeminiRejects(t *testing.T) {
	for body, want := range map[string]string{
		`{`:               "parse request body",
		`{"contents":[]}`: "user message",
		`{"contents":[{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + png + `"}}]}]}`:           "text prompt",
		`{"contents":[{"parts":[{"text":"x"},{"fileData":{"fileUri":"gs://a"}}]}]}`:                         "inlineData",
		`{"contents":[{"parts":[{"text":"x"},{"inlineData":{"mimeType":"audio/wav","data":"AA=="}}]}]}`:     "only image input",
		`{"contents":[{"parts":[{"text":"x"}]}],"generationConfig":{"imageConfig":{"aspectRatio":"wide"}}}`: "invalid aspectRatio",
		`{"contents":[{"parts":[{"text":"x"}]}],"generationConfig":{"imageConfig":{"imageSize":"huge"}}}`:   "invalid imageSize",
	} {
		_, err := ParseGemini("gpt-image-2", []byte(body))
		require.ErrorContains(t, err, want, body)
	}
}

func TestOpenAIBody(t *testing.T) {
	path, contentType, body, err := Request{Model: "gpt-image-2", Prompt: "a cat", N: 2, AspectRatio: "1:1"}.OpenAIBody()
	require.NoError(t, err)
	require.Equal(t, GenerationsPath, path)
	require.Equal(t, "application/json", contentType)
	require.JSONEq(t, `{"model":"gpt-image-2","prompt":"a cat","n":2,"size":"1024x1024"}`, string(body))

	path, contentType, body, err = Request{Model: "gpt-image-2", Prompt: "blue", Images: []Image{{"image/png", png}, {"image/jpeg", "/9j/AA=="}}}.OpenAIBody()
	require.NoError(t, err)
	require.Equal(t, EditsPath, path)
	_, params, err := mime.ParseMediaType(contentType)
	require.NoError(t, err)
	reader := multipart.NewReader(strings.NewReader(string(body)), params["boundary"])
	fields, files := map[string]string{}, []string{}
	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		require.NoError(t, nextErr)
		data, readErr := io.ReadAll(part)
		require.NoError(t, readErr)
		if part.FileName() == "" {
			fields[part.FormName()] = string(data)
			continue
		}
		files = append(files, part.FormName()+" "+part.FileName()+" "+part.Header.Get("Content-Type"))
	}
	require.Equal(t, map[string]string{"model": "gpt-image-2", "prompt": "blue", "n": "1"}, fields)
	require.Equal(t, []string{"image[] image-1.png image/png", "image[] image-2.jpg image/jpeg"}, files)

	_, _, _, err = Request{Prompt: "x", Images: []Image{{"image/png", "%%%"}}}.OpenAIBody()
	require.ErrorContains(t, err, "base64")
}

func TestGeminiResponseToOpenAI(t *testing.T) {
	result, err := ParseGeminiResponse([]byte(`{"candidates":[{"content":{"parts":[
		{"thought":true,"inlineData":{"mimeType":"image/png","data":"draft"}},
		{"text":"Here you go"},
		{"inlineData":{"mimeType":"image/png","data":"` + png + `"}}]}}],
		"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1290,"thoughtsTokenCount":5,"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":1290}]}}`))
	require.NoError(t, err)
	require.Len(t, result.Images, 1, "thinking drafts are not results")
	body, err := result.OpenAIJSON(7, false)
	require.NoError(t, err)
	root := gjson.ParseBytes(body)
	require.EqualValues(t, 7, root.Get("created").Int())
	require.Equal(t, png, root.Get("data.0.b64_json").String())
	require.Equal(t, "png", root.Get("output_format").String())
	require.EqualValues(t, 1295, root.Get("usage.output_tokens").Int())
	require.EqualValues(t, 1290, root.Get("usage.output_tokens_details.image_tokens").Int())

	body, err = result.OpenAIJSON(7, true)
	require.NoError(t, err)
	require.Equal(t, "data:image/png;base64,"+png, gjson.GetBytes(body, "data.0.url").String())

	events, err := result.OpenAIEvents(7, true)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(events), "event: image_edit.completed\ndata: {"))
	require.True(t, strings.HasSuffix(string(events), "}\n\n"))
}

func TestGeminiResponseWithoutImage(t *testing.T) {
	for body, want := range map[string]NoImageError{
		`{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`:                                {Refused: true},
		`{"candidates":[{"finishReason":"IMAGE_SAFETY"}]}`:                                       {Refused: true},
		`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"a free essay"}]}}]}`: {},
		`<html>`: {Unreadable: true},
	} {
		_, err := ParseGeminiResponse([]byte(body))
		var none *NoImageError
		require.ErrorAs(t, err, &none, body)
		require.Equal(t, want.Refused, none.Refused, body)
		require.Equal(t, want.Unreadable, none.Unreadable, body)
		require.NotContains(t, none.Message, "essay", "text the client does not pay for must not reach it")
	}
}

func TestOpenAIResponseToGemini(t *testing.T) {
	result, err := ParseOpenAIResponse([]byte(` {"output_format":"webp","data":[
		{"b64_json":"` + png + `"},{"url":"https://cdn.example/a.png"},{"url":"data:image/jpeg;base64,/9j/AA=="}],
		"usage":{"input_tokens":12,"output_tokens":400}}`))
	require.NoError(t, err)
	require.Equal(t, "image/png", result.Images[0].MIMEType, "the bytes win over the declared type")
	require.Equal(t, "image/jpeg", result.Images[2].MIMEType)
	body, err := result.GeminiJSON("gpt-image-2")
	require.NoError(t, err)
	root := gjson.ParseBytes(body)
	require.Equal(t, png, root.Get("candidates.0.content.parts.0.inlineData.data").String())
	require.Equal(t, "https://cdn.example/a.png", root.Get("candidates.1.content.parts.0.fileData.fileUri").String())
	require.EqualValues(t, 400, root.Get("usageMetadata.candidatesTokensDetails.0.tokenCount").Int())
	require.EqualValues(t, 412, root.Get("usageMetadata.totalTokenCount").Int())

	_, err = ParseOpenAIResponse([]byte(`{"data":[]}`))
	require.Error(t, err)
}

func TestNewImageDetectsType(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(png)
	require.NoError(t, err)
	require.Equal(t, Image{MIMEType: "image/png", Data: png}, NewImage("application/octet-stream", data))
}
