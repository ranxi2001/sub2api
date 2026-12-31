package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const imageBillingResponseLimit int64 = 64 << 20

// Opt-in settlement responses are spooled to a private temporary file. They
// cannot expose a successful image/usage event until the ledger commits. The
// upstream stream is still drained normally; only comment heartbeats go out early.
type imageBillingResponse struct {
	gin.ResponseWriter
	file         *os.File
	header       http.Header
	status, size int
	stream       bool
	bodyStarted  bool
	sse          bool
	flushed      bool
	failure      error
}

func newImageBillingResponse(writer gin.ResponseWriter, stream bool) (*imageBillingResponse, error) {
	file, err := os.CreateTemp("", "sub2api-image-settlement-*")
	if err != nil {
		return nil, err
	}
	// Unlink on Unix while retaining the open descriptor: a process crash cannot
	// leave generated images behind. Other platforms still remove it on close.
	_ = os.Remove(file.Name())
	return &imageBillingResponse{ResponseWriter: writer, file: file, header: writer.Header().Clone(), status: 200, size: -1, stream: stream}, nil
}
func (w *imageBillingResponse) Header() http.Header { return w.header }
func (w *imageBillingResponse) Status() int         { return w.status }
func (w *imageBillingResponse) Size() int           { return w.size }
func (w *imageBillingResponse) Written() bool       { return w.size >= 0 }
func (w *imageBillingResponse) WriteHeader(code int) {
	if !w.Written() {
		w.status = code
	}
}
func (w *imageBillingResponse) WriteHeaderNow() {
	if w.size < 0 {
		w.size = 0
	}
}
func (w *imageBillingResponse) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *imageBillingResponse) Write(b []byte) (int, error) {
	if w.stream && !w.sse && imageBillingComment(b) {
		// Queue/upstream keepalives can arrive before the actual protocol is
		// known, or between lines of a JSON fallback. They are not image data.
		return len(b), nil
	}
	w.WriteHeaderNow()
	if w.stream && !w.bodyStarted {
		if first := bytes.TrimSpace(b); len(first) > 0 {
			w.bodyStarted = true
			// An upstream can send a JSON object with an SSE Content-Type.
			// Do not commit SSE headers or comments before seeing the body.
			w.sse = first[0] != '{' && strings.HasPrefix(w.header.Get("Content-Type"), "text/event-stream")
		}
	}
	if int64(w.size)+int64(len(b)) > imageBillingResponseLimit {
		w.failure = errors.New("image billing response exceeds 64 MiB")
		return 0, w.failure
	}
	n, err := w.file.Write(b)
	w.size += n
	if err != nil {
		w.failure = err
	}
	return n, err
}

func imageBillingComment(body []byte) bool {
	comment := false
	for _, line := range bytes.Split(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if line[0] != ':' {
			return false
		}
		comment = true
	}
	return comment
}

func (w *imageBillingResponse) Flush() {
	// Never expose a provisional amount or image as a successful completion.
	if !w.sse {
		return
	}
	w.ResponseWriter.Header().Set("Content-Type", "text/event-stream")
	w.ResponseWriter.Header().Set("Cache-Control", "no-cache")
	w.ResponseWriter.Header().Set("X-Accel-Buffering", "no")
	_, _ = w.ResponseWriter.WriteString(": billing_pending\n\n")
	w.ResponseWriter.Flush()
}
func (w *imageBillingResponse) close() { _ = w.file.Close(); _ = os.Remove(w.file.Name()) }
func (w *imageBillingResponse) commitHeaders() {
	for k, v := range w.header {
		w.ResponseWriter.Header()[k] = v
	}
	w.ResponseWriter.Header().Del("Content-Length")
	w.ResponseWriter.Header().Del("ETag")
	w.ResponseWriter.WriteHeader(w.status)
}
func (w *imageBillingResponse) passthrough() {
	if w.flushed {
		return
	}
	w.flushed = true
	if w.status < http.StatusBadRequest {
		w.errorResponse("image_billing_unavailable", "Image settlement was not confirmed; do not automatically retry")
		return
	}
	if w.failure != nil {
		w.errorResponse("image_response_unavailable", "Image response could not be retained")
		return
	}
	w.commitHeaders()
	_, _ = w.file.Seek(0, io.SeekStart)
	_, _ = io.Copy(w.ResponseWriter, w.file)
	w.ResponseWriter.Flush()
}
func (w *imageBillingResponse) errorResponse(code, message string) {
	w.writeErrorResponse(http.StatusServiceUnavailable, "api_error", code, message)
}

// A rejected image has no settlement to wait for. Preserve its terminal error
// instead of replacing it with the generic unconfirmed-billing fallback.
func (w *imageBillingResponse) writeErrorResponse(status int, errType, code, message string) {
	if status < http.StatusBadRequest {
		status = http.StatusBadGateway
	}
	if errType == "" {
		errType = "upstream_error"
	}
	// Errors bypass commitHeaders; keep the explicit no-replay hint even
	// when the success body was only staged in our settlement buffer.
	if w.header.Get("X-Should-Retry") == "false" || code == "invalid_image_response" {
		w.ResponseWriter.Header().Set("X-Should-Retry", "false")
	}
	w.flushed = true
	payload, _ := json.Marshal(gin.H{"error": gin.H{"type": errType, "code": code, "message": message}})
	if w.sse || (w.stream && !w.bodyStarted) {
		w.ResponseWriter.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w.ResponseWriter, "event: error\ndata: %s\n\n", payload)
	} else {
		w.ResponseWriter.Header().Set("Content-Type", "application/json")
		w.ResponseWriter.WriteHeader(status)
		_, _ = w.ResponseWriter.Write(payload)
	}
	w.ResponseWriter.Flush()
}
func imageEquivalentPayload(body []byte, receipt service.ImageBillingReceipt, includeUsage bool) ([]byte, error) {
	var out map[string]json.RawMessage
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, errors.New("invalid image response")
	}
	delete(out, "billing")
	delete(out, "upstream_usage")
	if raw, ok := out["usage"]; ok {
		out["upstream_usage"] = raw
		delete(out, "usage")
	}
	if includeUsage {
		tokens, err := receipt.EquivalentTokens()
		if err != nil {
			return nil, err
		}
		out["usage"], _ = json.Marshal(gin.H{"input_tokens": 0, "output_tokens": tokens, "total_tokens": tokens})
		out["billing"], _ = json.Marshal(gin.H{"usage_kind": "billing_equivalent", "billing_mode": receipt.BillingMode, "actual_cost": receipt.ActualCost, "image_count": receipt.ImageCount, "output_price_per_million": service.ImageEquivalentOutputPricePerMillion, "minimum_charge": receipt.MinimumCharge, "minimum_charge_adjustment": receipt.MinimumChargeAdjustment})
	}
	return json.Marshal(out)
}

func isCompletedImageEvent(kind string, event map[string]json.RawMessage) bool {
	// Include the SSE event name when the payload omits type. Selection uses
	// the same completed image shapes as billing; the retained payload is unchanged.
	event["type"], _ = json.Marshal(kind)
	payload, err := json.Marshal(event)
	return err == nil && service.IsCompletedOpenAIImageEvent(payload)
}

func (w *imageBillingResponse) settle(receipt service.ImageBillingReceipt) error {
	if w.failure != nil {
		return w.failure
	}
	if _, err := receipt.EquivalentTokens(); err != nil {
		return err
	}
	_, _ = w.file.Seek(0, io.SeekStart)
	body, err := io.ReadAll(io.LimitReader(w.file, imageBillingResponseLimit+1))
	if err != nil {
		return err
	}
	var out []byte
	if !w.stream || bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		out, err = imageEquivalentPayload(body, receipt, true)
		w.header.Set("Content-Type", "application/json")
	} else {
		// Rewrite only JSON data events. Put the request total on the final image
		// event exactly once, including multi-image and partial-success responses.
		blocks := bytes.Split(bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n")), []byte("\n\n"))
		payloads := make([][]byte, len(blocks))
		last := -1
		for i, block := range blocks {
			var data [][]byte
			var eventName string
			for _, line := range bytes.Split(block, []byte("\n")) {
				if bytes.HasPrefix(line, []byte("data:")) {
					data = append(data, bytes.TrimPrefix(bytes.TrimPrefix(line, []byte("data:")), []byte(" ")))
				}
				if name, ok := bytes.CutPrefix(line, []byte("event:")); ok {
					eventName = string(bytes.TrimSpace(name))
				}
			}
			payload := bytes.Join(data, []byte("\n"))
			var event map[string]json.RawMessage
			if json.Unmarshal(payload, &event) != nil || event == nil {
				continue
			}
			payloads[i] = payload
			var kind string
			_ = json.Unmarshal(event["type"], &kind)
			if kind == "" {
				kind = eventName
			}
			if isCompletedImageEvent(kind, event) {
				last = i
			}
		}
		if last < 0 {
			return errors.New("image stream has no completed image event")
		}
		for i, payload := range payloads {
			if payload == nil {
				continue
			}
			rewritten, e := imageEquivalentPayload(payload, receipt, i == last)
			if e != nil {
				return e
			}
			var lines [][]byte
			for _, line := range bytes.Split(blocks[i], []byte("\n")) {
				if !bytes.HasPrefix(line, []byte("data:")) {
					lines = append(lines, line)
				}
			}
			lines = append(lines, append([]byte("data: "), rewritten...))
			blocks[i] = bytes.Join(lines, []byte("\n"))
		}
		out = bytes.Join(blocks, []byte("\n\n"))
		w.header.Set("Content-Type", "text/event-stream")
	}
	if err != nil {
		return err
	}
	w.flushed = true
	w.commitHeaders()
	_, err = w.ResponseWriter.Write(out)
	w.ResponseWriter.Flush()
	return err
}
