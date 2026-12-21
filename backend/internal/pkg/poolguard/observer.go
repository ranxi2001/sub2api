package poolguard

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
)

const observationLimit = 64 * 1024

// Outcome returns known=false for caller cancellations or unrecognized evidence.
// A completed HTTP 200 is never assumed to be a completed model response.
type Outcome struct{ Known, Failed bool }

// Body observes only the caller's reads and preserves bytes, errors and Close.
// It never reads ahead, repairs framing, retries, or retains user text after close.
type Body struct {
	io.ReadCloser
	ctx                                             context.Context
	status                                          int
	stream                                          bool
	protocol                                        string
	exclude                                         func(int, []byte) bool
	done                                            func(Outcome)
	once                                            sync.Once
	mu                                              sync.Mutex
	prefix, line, event                             []byte
	oversized, invalid, terminal, failure, excluded bool
	eof                                             bool
	readError                                       bool
}

func ObserveBody(body io.ReadCloser, ctx context.Context, status int, stream bool, protocol string, exclude func(int, []byte) bool, done func(Outcome)) *Body {
	return &Body{ReadCloser: body, ctx: ctx, status: status, stream: stream, protocol: protocol, exclude: exclude, done: done}
}
func (b *Body) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	if b.stream && b.status >= 200 && b.status < 300 {
		b.feed(p[:n])
	} else if len(b.prefix)+n <= observationLimit && !b.oversized {
		b.prefix = append(b.prefix, p[:n]...)
	} else {
		b.oversized = true
		b.prefix = nil
	}
	if err != nil {
		b.eof = err == io.EOF
		b.readError = err != io.EOF
	}
	b.mu.Unlock()
	if err != nil {
		b.finish()
	}
	return n, err
}
func (b *Body) Close() error { err := b.ReadCloser.Close(); b.finish(); return err }
func (b *Body) feed(p []byte) {
	for _, c := range p {
		if c != '\n' {
			if len(b.line) < observationLimit {
				b.line = append(b.line, c)
			} else {
				b.invalid = true
			}
			continue
		}
		line := bytes.TrimSuffix(b.line, []byte{'\r'})
		if len(line) == 0 {
			b.observe(b.event)
			b.event = b.event[:0]
		} else if bytes.HasPrefix(line, []byte("data:")) {
			data := bytes.TrimPrefix(line[5:], []byte{' '})
			if len(b.event)+len(data)+1 <= observationLimit {
				b.event = append(b.event, data...)
				b.event = append(b.event, '\n')
			} else {
				b.invalid = true
			}
		}
		b.line = b.line[:0]
	}
}
func (b *Body) observe(data []byte) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return
	}
	if bytes.Equal(data, []byte("[DONE]")) {
		// [DONE] is the standard SSE terminator for OpenAI-compatible
		// streams. Some upstreams end a successful stream with [DONE]
		// but no protocol-specific terminal event (no finish_reason,
		// response.completed or message_stop); without this, the guard
		// records those streams as missing-terminal failures. Only the
		// streaming path is affected: a non-stream body is never an SSE
		// sentinel. An earlier failure event still wins in finish().
		if b.stream {
			b.terminal = true
		}
		return
	}
	if !gjson.ValidBytes(data) {
		b.invalid = true
		return
	}
	v := gjson.ParseBytes(data)
	kind := v.Get("type").String()
	if kind == "error" || kind == "response.failed" || kind == "response.incomplete" || v.Get("error").IsObject() || v.Get("response.error").IsObject() {
		if excludedError(data) || (b.exclude != nil && b.exclude(502, data)) {
			b.excluded = true
		} else {
			b.failure = true
		}
		return
	}
	switch b.protocol {
	case "messages":
		if b.stream {
			b.terminal = b.terminal || kind == "message_stop"
		} else {
			b.terminal = kind == "message" && v.Get("content").IsArray() && v.Get("stop_reason").Type == gjson.String
		}
	case "responses":
		b.terminal = b.terminal || kind == "response.completed" || v.Get("status").String() == "completed"
	case "chat":
		for _, choice := range v.Get("choices").Array() {
			if reason := choice.Get("finish_reason"); reason.Type == gjson.String && reason.String() != "" {
				b.terminal = true
			}
		}
	case "gemini":
		for _, candidate := range v.Get("candidates").Array() {
			if candidate.Get("finishReason").String() != "" {
				b.terminal = true
			}
		}
	}
}
func excludedError(data []byte) bool {
	// Only machine labels or the existing explicit context matcher classify a
	// request rejection. A generic upstream_error/forbidden is not a user defect.
	v := gjson.ParseBytes(data)
	for _, path := range []string{"error.type", "error.code", "response.error.type", "response.error.code"} {
		switch strings.ToLower(v.Get(path).String()) {
		case "invalid_request_error", "invalid_argument", "context_length_exceeded", "content_policy_violation", "content_filter", "moderation_blocked", "safety_violation", "model_not_found", "unsupported_parameter":
			return true
		}
	}
	return false
}

func authenticationError(status int, data []byte) bool {
	if status != 401 && status != 403 {
		return false
	}
	if !gjson.ValidBytes(data) {
		return status == 401
	}
	v := gjson.ParseBytes(data)
	// A specific request rejection wins over broad permission/authentication
	// types. Only credential/account codes override invalid_request_error.
	for _, path := range []string{"error.code", "response.error.code", "error.type", "response.error.type"} {
		switch strings.ToLower(v.Get(path).String()) {
		case "invalid_argument", "context_length_exceeded", "content_policy_violation", "content_filter", "moderation_blocked", "safety_violation", "model_not_found", "unsupported_parameter":
			return false
		}
	}
	// Ordinary 401s remain authentication failures after the specific code veto.
	if status == 401 {
		return true
	}
	switch v.Get("error.type").String() {
	case "authentication_error", "permission_error":
		return true
	}
	switch v.Get("error.code").String() {
	case "invalid_api_key", "insufficient_quota", "insufficient_balance":
		return true
	}
	return false
}

func (b *Body) finish() {
	b.once.Do(func() {
		b.mu.Lock()
		if b.stream && b.eof {
			if len(b.line) > 0 {
				b.feed([]byte{'\n'})
			}
			b.observe(b.event)
		}
		out := Outcome{}
		if b.ctx.Err() == nil {
			if b.status >= 400 {
				complete := b.eof && !b.oversized
				valid := complete && gjson.ValidBytes(b.prefix)
				contextRejected := complete && (b.status != 401 || valid) && b.exclude != nil && b.exclude(b.status, b.prefix)
				auth := !contextRejected && ((b.status == 401 && !valid) || (complete && authenticationError(b.status, b.prefix)))
				requestRejected := complete && (excludedError(b.prefix) || contextRejected)
				if auth {
					out = Outcome{true, true}
				} else if !requestRejected {
					// Ambiguous request-shaped 4xx errors do not disable a whole pool.
					if b.status == 429 || b.status >= 500 {
						out = Outcome{true, true}
					}
				}
			} else if b.status >= 200 && b.status < 300 {
				if !b.stream && b.eof && !b.oversized {
					b.observe(b.prefix)
				}
				switch {
				case b.excluded:
				case b.failure:
					out = Outcome{true, true}
				case b.terminal && !b.invalid:
					// A protocol terminal event (response.completed,
					// finish_reason, message_stop, finishReason or the
					// [DONE] sentinel) proves the model response
					// completed. Streaming handlers intentionally close
					// the upstream body as soon as the terminal event has
					// been written downstream instead of draining to EOF,
					// because keep-alive / HTTP/2 upstreams may hold the
					// stream open; closing the body then ends the reader
					// goroutine's pending read with a non-EOF error (or
					// finish() runs from Close with no EOF at all). That
					// teardown is the gateway's own doing, not an
					// upstream failure, so a terminal event wins over
					// readError and missing EOF. An earlier failure event
					// still wins above, and a stream with no terminal
					// event is unaffected.
					out = Outcome{true, false}
				case b.readError:
					out = Outcome{true, true}
				case b.eof && b.stream && !b.invalid && b.protocol != "":
					out = Outcome{true, true}
				}
			}
		}
		b.prefix = nil
		b.line = nil
		b.event = nil
		b.mu.Unlock()
		b.done(out)
	})
}
