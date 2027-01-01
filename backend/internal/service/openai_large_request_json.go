//go:build goexperiment.jsonv2

package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
)

// Match Decoder.UseNumber for arbitrary nested request fields. In particular,
// never round opaque IDs or convert a number to a quoted JSON string.
var openAIRequestNumbers = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(func(dec *jsontext.Decoder, dst *any) error {
	if dec.PeekKind() != '0' {
		return errors.ErrUnsupported
	}
	raw, err := dec.ReadValue()
	if err == nil {
		*dst = json.Number(raw)
	}
	return err
}))

func decodeOpenAIRequestMap(body []byte, dst *map[string]any) error {
	if len(body) < largeOpenAIRequestBytes {
		return decodeOpenAIJSONUseNumber(body, dst)
	}
	// Decode the already-buffered slice directly. json.Decoder.Decode otherwise
	// builds another contiguous copy of the entire request before parsing it.
	return jsonv2.Unmarshal(body, dst, json.DefaultOptionsV1(), openAIRequestNumbers)
}

func marshalOpenAIForwardBody(body map[string]any, originalSize int) ([]byte, error) {
	if originalSize < largeOpenAIRequestBytes {
		return marshalOpenAIUpstreamJSON(body)
	}
	// Most changes only affect small metadata fields. Stream into one pre-sized
	// output. Hide the concrete buffer so jsontext does not grow it to maintain
	// spare capacity after writing the last token.
	var buf bytes.Buffer
	buf.Grow(originalSize + (64 << 10))
	if err := jsonv2.MarshalWrite(struct{ io.Writer }{&buf}, body, json.DefaultOptionsV1(), jsontext.EscapeForHTML(false)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Read from the existing input buffer. The decoder rejects duplicate names.
// Depth 128 can contain an empty container, but no further values.
func openAIEncryptedJSONUnambiguous(payload []byte) bool {
	d := jsontext.NewDecoder(bytes.NewBuffer(payload), jsontext.AllowInvalidUTF8(true))
	for {
		if d.StackDepth() > 128 {
			if kind := d.PeekKind(); kind != ']' && kind != '}' {
				return false
			}
		}
		_, err := d.ReadToken()
		if err != nil {
			return false
		}
		if d.StackDepth() == 0 {
			_, err = d.ReadToken()
			return err == io.EOF
		}
	}
}

// Keep exactly the v1 [previous, raw content] encoding. The borrowed slice
// is read synchronously, never modified, cached or returned to a pool here.
func largeOpenAIDiscoveryDigest(previous, content string) string {
	raw := json.RawMessage(streamEventBytes(content))
	if !json.Valid(raw) {
		return ""
	}
	value := []any{previous, raw}
	var buf bytes.Buffer
	// The streaming encoder reserves 25% spare space after a flush.
	buf.Grow(len(raw) + len(raw)/4 + 4096)
	if err := jsonv2.MarshalWrite(&buf, value, json.DefaultOptionsV1()); err != nil {
		return openAIToolHash(value)
	}
	digest := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(digest[:])
}
