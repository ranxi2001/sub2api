package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Observation has a bounded budget, independent of forwarding. Oversized or
// unrecognized usage remains unknown; payload delivery never waits for a frame.
const anthropicPayloadObservationLimit = 1 << 20

type anthropicPayloadObserver struct {
	usage                     ClaudeUsage
	observed                  AnthropicPayloadUsage
	line, data                []byte
	discardLine, discardEvent bool
	model                     *upstreamResponseModelObserver
}

// Nil means unknown; a pointer to zero means explicitly measured zero. Keep
// cache-only/partial measurements even when the remaining totals are unknown.
type AnthropicPayloadUsage struct {
	OutputFinal     bool `json:"output_final"`
	Input           *int `json:"input_tokens,omitempty"`
	Output          *int `json:"output_tokens,omitempty"`
	CacheRead       *int `json:"cache_read_input_tokens,omitempty"`
	CacheCreation   *int `json:"cache_creation_input_tokens,omitempty"`
	CacheCreation5m *int `json:"cache_creation_5m_input_tokens,omitempty"`
	CacheCreation1h *int `json:"cache_creation_1h_input_tokens,omitempty"`
}

func (u AnthropicPayloadUsage) any() bool {
	return u.Input != nil || u.Output != nil || u.CacheRead != nil || u.CacheCreation != nil || u.CacheCreation5m != nil || u.CacheCreation1h != nil
}
func (u AnthropicPayloadUsage) complete() bool {
	return u.Input != nil && u.Output != nil && u.OutputFinal
}

func (o *anthropicPayloadObserver) observe(data []byte, stream bool) {
	if !gjson.ValidBytes(data) {
		return
	}
	parsed := gjson.ParseBytes(data)
	node := parsed.Get("usage")
	if parsed.Get("type").String() == "message_start" {
		node = parsed.Get("message.usage")
	}
	validCount := func(v gjson.Result) bool {
		return v.Type == gjson.Number && v.Float() >= 0 && v.Float() == float64(v.Int())
	}
	for _, field := range []struct {
		path   string
		target **int
	}{
		{"input_tokens", &o.observed.Input}, {"output_tokens", &o.observed.Output},
		{"cache_read_input_tokens", &o.observed.CacheRead}, {"cache_creation_input_tokens", &o.observed.CacheCreation},
		{"cache_creation.ephemeral_5m_input_tokens", &o.observed.CacheCreation5m},
		{"cache_creation.ephemeral_1h_input_tokens", &o.observed.CacheCreation1h},
	} {
		if value := node.Get(field.path); validCount(value) {
			count := int(value.Int())
			*field.target = &count
		}
	}
	if validCount(node.Get("output_tokens")) && (!stream || parsed.Get("type").String() == "message_delta") {
		o.observed.OutputFinal = true
	}
	if stream {
		parseSSEUsagePassthrough(string(data), &o.usage)
	} else {
		o.usage = *parseClaudeUsageFromResponseBody(data)
	}
	// Preserve explicit zeros too; the shared compatible parser only replaces
	// positive totals. No inference fills an absent native measurement.
	for _, field := range []struct {
		observed *int
		target   *int
	}{
		{o.observed.Input, &o.usage.InputTokens}, {o.observed.Output, &o.usage.OutputTokens},
		{o.observed.CacheRead, &o.usage.CacheReadInputTokens}, {o.observed.CacheCreation, &o.usage.CacheCreationInputTokens},
		{o.observed.CacheCreation5m, &o.usage.CacheCreation5mTokens}, {o.observed.CacheCreation1h, &o.usage.CacheCreation1hTokens},
	} {
		if field.observed != nil {
			*field.target = *field.observed
		}
	}
	if o.model != nil {
		o.model.ObserveAnthropic(data)
	}
}

func (o *anthropicPayloadObserver) feed(p []byte) {
	for _, b := range p {
		if b != '\n' {
			if len(o.line) < anthropicPayloadObservationLimit && !o.discardLine {
				o.line = append(o.line, b)
			} else {
				o.discardLine = true
				o.discardEvent = true
			}
			continue
		}
		line := bytes.TrimSuffix(o.line, []byte{'\r'})
		if len(line) == 0 && !o.discardLine {
			if !o.discardEvent {
				o.observe(bytes.TrimSuffix(o.data, []byte{'\n'}), true)
			}
			o.data = o.data[:0]
			o.discardEvent = false
		} else if !o.discardEvent && bytes.HasPrefix(line, []byte("data:")) {
			value := bytes.TrimPrefix(line[5:], []byte{' '})
			if len(o.data)+len(value)+1 <= anthropicPayloadObservationLimit {
				o.data = append(o.data, value...)
				o.data = append(o.data, '\n')
			} else {
				o.discardEvent = true
			}
		}
		o.line = o.line[:0]
		o.discardLine = false
	}
}

func (o *anthropicPayloadObserver) finish() {
	// EOF can leave a complete usage JSON record without its blank separator.
	// Observe it if possible without completing or changing the client payload.
	if len(o.line) > 0 {
		o.feed([]byte{'\n'})
	}
	if !o.discardEvent {
		o.observe(bytes.TrimSuffix(o.data, []byte{'\n'}), true)
	}
}

func (s *GatewayService) relayAnthropicPayload(ctx context.Context, resp *http.Response, c *gin.Context, account *Account, stream bool, start time.Time) (*streamingResult, error) {
	observer := anthropicPayloadObserver{model: upstreamResponseModelObserverFromContext(c)}
	result := &streamingResult{usage: &observer.usage, usageUnavailable: true, passthroughUsage: &observer.observed}
	if s.rateLimitService != nil {
		s.rateLimitService.UpdateSessionWindow(ctx, account, resp.Header)
	}
	writeAnthropicPassthroughResponseHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		c.Header("Content-Type", contentType)
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" {
		c.Header("Content-Encoding", encoding)
	}
	// Even an administrator's header allowlist must not expose credentials or
	// connection-specific headers. Entity framing is owned by this HTTP server.
	for _, value := range resp.Header.Values("Connection") {
		for _, key := range strings.Split(value, ",") {
			c.Writer.Header().Del(strings.TrimSpace(key))
		}
	}
	for _, key := range []string{"Authorization", "Proxy-Authorization", "X-Api-Key", "X-Goog-Api-Key", "Cookie", "Set-Cookie", "Connection", "Proxy-Connection", "Keep-Alive", "Transfer-Encoding", "TE", "Trailer", "Upgrade", "Content-Length"} {
		c.Writer.Header().Del(key)
	}
	c.Status(resp.StatusCode)
	c.Writer.WriteHeaderNow()
	// Closing the body on cancellation also unblocks a pending Read. No detached
	// goroutine reads provider content after the client has left.
	stopClose := context.AfterFunc(ctx, func() { _ = resp.Body.Close() })
	defer stopClose()
	var body []byte
	oversized := false
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			result.clientDisconnect = true
			return result, err
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if result.firstTokenMs == nil && stream {
				elapsed := int(time.Since(start).Milliseconds())
				result.firstTokenMs = &elapsed
			}
			// Forward first; parsing can never suppress, replace or reorder bytes.
			written, writeErr := c.Writer.Write(buf[:n])
			if stream {
				observer.feed(buf[:n])
			} else if !oversized {
				if len(body)+n <= anthropicPayloadObservationLimit {
					body = append(body, buf[:n]...)
				} else {
					body = nil
					oversized = true
				}
			}
			result.usageUnavailable = !observer.observed.any()
			if writeErr != nil {
				result.clientDisconnect = true
				return result, writeErr
			}
			if written != n {
				result.clientDisconnect = true
				return result, io.ErrShortWrite
			}
			if stream {
				if err := FlushGatewayResponse(c.Writer); err != nil {
					result.clientDisconnect = true
					return result, err
				}
			}
		}
		if readErr != nil {
			if stream {
				observer.finish()
			}
			if !stream && !oversized {
				observer.observe(body, false)
			}
			result.usageUnavailable = !observer.observed.any()
			if readErr == io.EOF {
				return result, nil
			}
			return result, readErr
		}
	}
}
