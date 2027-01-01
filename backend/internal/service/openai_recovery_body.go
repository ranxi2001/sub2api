package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/tidwall/gjson"
)

// Borrow a view only for the current recovery pass. Array and ForEach can
// disagree on malformed or non-array inputs. Preserve both paths for those.
func recoveryInputView(body []byte) (gjson.Result, []gjson.Result, bool) {
	input := gjson.Get(openAIWSPayloadStringView(body), "input")
	var items []gjson.Result
	reuseItems := input.IsArray() && len(input.Raw) >= largeOpenAIRequestBytes && json.Valid(streamEventBytes(input.Raw))
	if reuseItems {
		input.ForEach(func(_, item gjson.Result) bool {
			items = append(items, item)
			return true
		})
	} else {
		items = input.Array()
	}
	return input, items, reuseItems
}

func recoveryHasToolResult(input gjson.Result, items []gjson.Result, reuseItems bool) bool {
	if reuseItems {
		for _, item := range items {
			if isCodexToolCallOutputItemType(item.Get("type").String()) {
				return true
			}
		}
		return false
	}
	var found bool
	input.ForEach(func(_, item gjson.Result) bool {
		found = isCodexToolCallOutputItemType(item.Get("type").String())
		return !found
	})
	return found
}

// Keep Array's scalar/object and malformed-input behavior. For large valid
// arrays, stop as soon as a matching part determines the result.
func openAI409AnyContentPart(value gjson.Result, match func(gjson.Result) bool) bool {
	if value.IsArray() && len(value.Raw) >= largeOpenAIRequestBytes && json.Valid(streamEventBytes(value.Raw)) {
		found := false
		value.ForEach(func(_, part gjson.Result) bool {
			found = match(part)
			return !found
		})
		return found
	}
	for _, part := range value.Array() {
		if match(part) {
			return true
		}
	}
	return false
}

// Mint this reader only alongside the actual POST body. Replacing GetBody
// also replaces the only route to this request-local view.
func newRecoveryWireRequest(ctx context.Context, target string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err == nil && len(body) >= largeOpenAIRequestBytes {
		req.GetBody = func() (io.ReadCloser, error) {
			return &recoveryWireReader{remaining: body[:len(body):len(body)]}, nil
		}
	}
	return req, err
}

// Keep independent cursors and the io.WriterTo behavior of the original
// io.NopCloser(bytes.NewReader(body)). Body itself remains untouched.
type recoveryWireReader struct {
	remaining []byte
}

func (r *recoveryWireReader) Read(p []byte) (int, error) {
	if len(r.remaining) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.remaining)
	r.remaining = r.remaining[n:]
	return n, nil
}

func (r *recoveryWireReader) WriteTo(w io.Writer) (int64, error) {
	n, err := bytes.NewReader(r.remaining).WriteTo(w)
	r.remaining = r.remaining[n:]
	return n, err
}

func (*recoveryWireReader) Close() error { return nil }

// Borrow only for synchronous, read-only recovery checks. A different
// GetBody (including a rewrite of the same size) must be read as supplied.
func readRecoveryWireBody(reader io.ReadCloser) ([]byte, error) {
	if r, ok := reader.(*recoveryWireReader); ok {
		body := r.remaining
		r.remaining = nil
		return body, nil
	}
	return io.ReadAll(reader)
}
