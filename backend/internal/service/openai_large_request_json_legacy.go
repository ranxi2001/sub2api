//go:build !goexperiment.jsonv2

package service

// Keep builds with GOEXPERIMENT=nojsonv2 on the original codec.
func decodeOpenAIRequestMap(body []byte, dst *map[string]any) error {
	return decodeOpenAIJSONUseNumber(body, dst)
}

func marshalOpenAIForwardBody(body map[string]any, _ int) ([]byte, error) {
	return marshalOpenAIUpstreamJSON(body)
}
