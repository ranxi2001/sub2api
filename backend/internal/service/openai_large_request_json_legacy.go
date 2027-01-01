//go:build !goexperiment.jsonv2

package service

import (
	"bytes"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

// Keep builds with GOEXPERIMENT=nojsonv2 on the original codec.
func decodeOpenAIRequestMap(body []byte, dst *map[string]any) error {
	return decodeOpenAIJSONUseNumber(body, dst)
}

func marshalOpenAIForwardBody(body map[string]any, _ int) ([]byte, error) {
	return marshalOpenAIUpstreamJSON(body)
}

func openAIEncryptedJSONUnambiguous(payload []byte) bool {
	d := json.NewDecoder(bytes.NewReader(payload))
	d.UseNumber()
	return apicompat.UniqueJSONDocument(d, 128)
}

func largeOpenAIDiscoveryDigest(previous, content string) string {
	if !json.Valid([]byte(content)) {
		return ""
	}
	return openAIToolHash([]any{previous, json.RawMessage(content)})
}
