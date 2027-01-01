package openaivideo

import (
	"bytes"
	"mime"
	"mime/multipart"
	"strings"

	"github.com/MoeForge/moego/ojson"
)

// HasBridgeFileReference recognizes the reserved namespace even for an
// expired, forged or malformed ID. Such references must never reach an
// upstream /files route. Do not parse quoted text, schemas or tool arguments.
func HasBridgeFileReference(body []byte) bool {
	if !hasBridgeFileIDPrefix(body) && !bytes.Contains(body, unicodeASCIIEscapeMarkerBytes) {
		return false
	}
	return hasBridgeFileReference(ojson.GetBytesNoCopy(body, "@this"), 0)
}

func hasBridgeFileReference(item ojson.Result, depth int) bool {
	// Responses envelopes, messages, parts and nested file objects are
	// shallow. Bound recursion on adversarial arrays or repeated envelopes.
	if depth > 16 || (!item.IsObject() && !item.IsArray()) {
		return false
	}
	array := item.IsArray()
	found := false
	item.ForEach(func(key, value ojson.Result) bool {
		if array {
			found = hasBridgeFileReference(value, depth+1)
			return !found
		}
		field := strings.ToLower(key.Str)
		switch field {
		case "file_id":
			found = value.Type == ojson.String && strings.HasPrefix(strings.TrimSpace(value.Str), fileIDPrefix)
		case "input", "output", "content", "messages", "file", "files", "attachments", "item", "response", "image_file", "input_file", "input_audio", "input_video_reference":
			if field == "input" && item.Get("type").String() == "custom_tool_call" {
				return true
			}
			found = hasBridgeFileReference(value, depth+1)
		}
		return !found
	})
	return found
}

// IsMP4Upload routes by the file part's declared type or filename only.
// Store.Upload validates the full form, quota, ownership and MP4 structure.
// NextRawPart skips unrelated form parts without buffering the upload again.
func IsMP4Upload(contentType string, body []byte) bool {
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil || media != "multipart/form-data" || params["boundary"] == "" {
		return false
	}
	parts := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		p, err := parts.NextRawPart()
		if err != nil {
			return false
		}
		if p.FormName() != "file" {
			continue
		}
		declared, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		if strings.HasSuffix(strings.ToLower(strings.TrimSpace(p.FileName())), ".mp4") ||
			strings.HasPrefix(declared, "video/") || declared == "application/mp4" {
			return true
		}
	}
}

// The reserved prefix must match in full. Start at its first dash since
// ordinary Base64 has no dashes. Leave escaped spellings to the caller.
func hasBridgeFileIDPrefix(body []byte) bool {
	if len(body) >= 1<<20 {
		const offset = len("file")
		for range 128 {
			i := bytes.IndexByte(body[offset:], '-')
			if i < 0 {
				return false
			}
			body = body[i:]
			if bytes.HasPrefix(body, []byte(fileIDPrefix)) {
				return true
			}
			body = body[1:]
		}
	}
	return bytes.Contains(body, []byte(fileIDPrefix))
}
