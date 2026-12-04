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
	inputKnown, outputKnown   bool
	line, data                []byte
	discardLine, discardEvent bool
	model                     *upstreamResponseModelObserver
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
	input, output := node.Get("input_tokens"), node.Get("output_tokens")
	if validCount(input) {
		o.inputKnown = true
	}
	if validCount(output) {
		o.outputKnown = true
	}
	if stream {
		parseSSEUsagePassthrough(string(data), &o.usage)
	} else {
		o.usage = *parseClaudeUsageFromResponseBody(data)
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

func (s *GatewayService) relayAnthropicPayload(ctx context.Context, resp *http.Response, c *gin.Context, account *Account, stream bool, start time.Time) (*streamingResult, error) {
	observer := anthropicPayloadObserver{model: upstreamResponseModelObserverFromContext(c)}
	result := &streamingResult{usage: &observer.usage, usageUnavailable: true}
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
			result.usageUnavailable = !observer.inputKnown || !observer.outputKnown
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
			if !stream && !oversized {
				observer.observe(body, false)
			}
			result.usageUnavailable = !observer.inputKnown || !observer.outputKnown
			if readErr == io.EOF {
				return result, nil
			}
			return result, readErr
		}
	}
}
