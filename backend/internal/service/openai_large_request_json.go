//go:build goexperiment.jsonv2

package service

import (
	"bytes"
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
