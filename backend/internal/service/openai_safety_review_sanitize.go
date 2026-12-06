package service

import (
	"bytes"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var openAISafetyReviewDetailPaths = []string{"response.error.misalignment", "error.misalignment"}

// stripOpenAISafetyReviewDetailsForClient removes the upstream safety-review body
// from a client-visible response.failed / error event. A shared OAuth account can
// return an explanation that belongs to another downstream user's session; the
// stable status, code and message are kept. Other payloads are returned as-is
// without allocation. The bool is false only when the delete itself failed.
func stripOpenAISafetyReviewDetailsForClient(payload []byte) ([]byte, bool) {
	if !bytes.Contains(payload, []byte("misalignment")) {
		return payload, true
	}
	return stripOpenAISafetyReviewDetailsForClientEvent(payload, gjson.GetBytes(payload, "type").String())
}

// stripOpenAISafetyReviewDetailsForClientEvent strips using an already resolved
// event type, so SSE frames whose data omits "type" (the event: line names it)
// are still covered.
func stripOpenAISafetyReviewDetailsForClientEvent(payload []byte, eventType string) ([]byte, bool) {
	if eventType != "response.failed" && eventType != "error" {
		return payload, true
	}
	if !bytes.Contains(payload, []byte("misalignment")) {
		return payload, true
	}
	updated := payload
	for _, path := range openAISafetyReviewDetailPaths {
		if !gjson.GetBytes(updated, path).Exists() {
			continue
		}
		next, err := sjson.DeleteBytes(updated, path)
		if err != nil {
			return payload, false
		}
		updated = next
	}
	return updated, true
}

// stripOpenAISafetyReviewDetailsFromFailedResponseForClient is the non-streaming
// counterpart: payload is a bare Responses object, stripped only when failed.
func stripOpenAISafetyReviewDetailsFromFailedResponseForClient(payload []byte) []byte {
	if !bytes.Contains(payload, []byte("misalignment")) ||
		gjson.GetBytes(payload, "status").String() != "failed" ||
		!gjson.GetBytes(payload, "error.misalignment").Exists() {
		return payload
	}
	next, err := sjson.DeleteBytes(payload, "error.misalignment")
	if err != nil {
		return payload
	}
	return next
}
