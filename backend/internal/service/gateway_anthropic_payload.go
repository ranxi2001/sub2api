package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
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
	// Invalid is monotonic: a later valid record cannot erase bad accounting
	// evidence. Valid fields remain available for partial-usage diagnostics.
	Invalid               bool `json:"invalid"`
	CacheBreakdownPresent bool `json:"cache_breakdown_present"`
	OutputFinal           bool `json:"output_final"`
	Input                 *int `json:"input_tokens,omitempty"`
	Output                *int `json:"output_tokens,omitempty"`
	CacheRead             *int `json:"cache_read_input_tokens,omitempty"`
	CacheCreation         *int `json:"cache_creation_input_tokens,omitempty"`
	CacheCreation5m       *int `json:"cache_creation_5m_input_tokens,omitempty"`
	CacheCreation1h       *int `json:"cache_creation_1h_input_tokens,omitempty"`
}

func (u AnthropicPayloadUsage) any() bool {
	return u.Input != nil || u.Output != nil || u.CacheRead != nil || u.CacheCreation != nil || u.CacheCreation5m != nil || u.CacheCreation1h != nil
}
func (u AnthropicPayloadUsage) complete() bool {
	return !u.Invalid && u.Input != nil && u.Output != nil && u.OutputFinal &&
		(!u.CacheBreakdownPresent || (u.CacheCreation != nil && u.CacheCreation5m != nil && u.CacheCreation1h != nil))
}

// nativeAnthropicCounter parses the JSON number lexeme exactly. Float64/Int
// coercion can round fractions or overflow; never use it for accounting. Decimal
// and exponent forms are accepted only if their exact value is a bounded integer.
func nativeAnthropicCounter(value gjson.Result) (int, bool) {
	if value.Type != gjson.Number {
		return 0, false
	}
	raw := value.Raw
	negative := strings.HasPrefix(raw, "-")
	raw = strings.TrimPrefix(raw, "-")
	var exponent int64
	if index := strings.IndexAny(raw, "eE"); index >= 0 {
		var err error
		exponent, err = strconv.ParseInt(raw[index+1:], 10, 32)
		if err != nil {
			return 0, false
		}
		raw = raw[:index]
	}
	fractionDigits := 0
	if index := strings.IndexByte(raw, '.'); index >= 0 {
		fractionDigits = len(raw) - index - 1
		raw = raw[:index] + raw[index+1:]
	}
	digits := strings.TrimLeft(raw, "0")
	if digits == "" {
		return 0, raw != ""
	}
	if negative {
		return 0, false
	}
	scale := exponent - int64(fractionDigits)
	if scale < 0 {
		if -scale > int64(len(digits)) {
			return 0, false
		}
		cut := len(digits) + int(scale)
		if strings.Trim(digits[cut:], "0") != "" {
			return 0, false
		}
		digits = digits[:cut]
	} else {
		// Bound before allocating exponent padding (including 1e999999999).
		if int64(len(digits))+scale > int64(len(strconv.Itoa(int(^uint(0)>>1)))) {
			return 0, false
		}
		digits += strings.Repeat("0", int(scale))
	}
	count, err := strconv.ParseUint(digits, 10, strconv.IntSize-1)
	return int(count), err == nil
}

func (o *anthropicPayloadObserver) counter(value gjson.Result, target **int) bool {
	count, valid := nativeAnthropicCounter(value)
	if !valid {
		o.observed.Invalid = true
		return false
	}
	*target = &count
	return true
}

func (o *anthropicPayloadObserver) checkNativeTotals() {
	u := &o.observed
	maxCount := int(^uint(0) >> 1)
	// Compare each known TTL bucket even when its sibling is absent. Missing
	// buckets/totals stay unknown; none is inferred from another measurement.
	for _, bucket := range []*int{u.CacheCreation5m, u.CacheCreation1h} {
		if bucket != nil && u.CacheCreation != nil && *bucket > *u.CacheCreation {
			u.Invalid = true
		}
	}
	if u.CacheCreation5m != nil && u.CacheCreation1h != nil {
		if *u.CacheCreation5m > maxCount-*u.CacheCreation1h {
			u.Invalid = true
		} else if u.CacheCreation != nil && *u.CacheCreation5m+*u.CacheCreation1h != *u.CacheCreation {
			u.Invalid = true
		}
	}
	// The downstream token ledger adds these disjoint native buckets as ints.
	// Reject an overflowing aggregate even when each individual count fits.
	total := 0
	for _, value := range []*int{u.Input, u.Output, u.CacheRead, u.CacheCreation} {
		if value == nil {
			continue
		}
		if *value > maxCount-total {
			u.Invalid = true
			return
		}
		total += *value
	}
}

func (o *anthropicPayloadObserver) observe(data []byte, stream bool) {
	if !gjson.ValidBytes(data) {
		// Non-JSON/nonfinite metering cannot repair earlier observations. This
		// only affects settlement; the relay has already delivered these bytes.
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("[DONE]")) {
			o.observed.Invalid = true
		}
		return
	}
	parsed := gjson.ParseBytes(data)
	kind := parsed.Get("type").String()
	parsed.ForEach(func(key, value gjson.Result) bool {
		if kind == "message_start" && key.String() == "message" {
			if !value.IsObject() {
				o.observed.Invalid = true
				return true
			}
			value.ForEach(func(key, value gjson.Result) bool {
				if key.String() == "usage" {
					o.observeNativeUsage(value, kind, stream)
				}
				return true
			})
		} else if kind != "message_start" && key.String() == "usage" {
			o.observeNativeUsage(value, kind, stream)
		}
		return true
	})
	o.checkNativeTotals()
	// Project ONLY validated native observations. Shared compatibility parsers
	// infer aliases, clamp and coerce; their behavior is not used in payload mode.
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

func (o *anthropicPayloadObserver) observeNativeUsage(node gjson.Result, kind string, stream bool) {
	if node.Exists() {
		if !node.IsObject() {
			o.observed.Invalid = true
		} else {
			if !stream || kind == "message_delta" {
				if snapshot, valid := o.usage.observeCompactionUsage(node); snapshot {
					// Do not inherit pre-compaction cache buckets or input from message_start.
					o.observed = AnthropicPayloadUsage{Invalid: o.observed.Invalid || !valid}
				} else if o.usage.compaction != nil {
					return // Later deltas without iterations do not change a snapshot.
				}
			} else if o.usage.compaction != nil {
				return
			}
			// Iterate fields so duplicate invalid-present values cannot hide
			// behind a valid first value. Provider aliases are deliberately ignored.
			node.ForEach(func(key, value gjson.Result) bool {
				switch key.String() {
				case "input_tokens":
					o.counter(value, &o.observed.Input)
				case "output_tokens":
					if o.counter(value, &o.observed.Output) && (!stream || kind == "message_delta") {
						o.observed.OutputFinal = true
					}
				case "cache_read_input_tokens":
					o.counter(value, &o.observed.CacheRead)
				case "cache_creation_input_tokens":
					o.counter(value, &o.observed.CacheCreation)
				case "cache_creation":
					o.observed.CacheBreakdownPresent = true
					if !value.IsObject() {
						o.observed.Invalid = true
						break
					}
					value.ForEach(func(key, value gjson.Result) bool {
						switch key.String() {
						case "ephemeral_5m_input_tokens":
							o.counter(value, &o.observed.CacheCreation5m)
						case "ephemeral_1h_input_tokens":
							o.counter(value, &o.observed.CacheCreation1h)
						}
						return true
					})
				}
				return true
			})
		}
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
				o.observed.Invalid = true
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
				o.observed.Invalid = true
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
	return s.relayAnthropicPayloadWithDrain(ctx, ctx, nil, resp, c, account, stream, start)
}

func (s *GatewayService) relayAnthropicPayloadWithDrain(ctx, clientCtx context.Context, disconnect context.CancelFunc, resp *http.Response, c *gin.Context, account *Account, stream bool, start time.Time) (*streamingResult, error) {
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
	if disconnect != nil && clientCtx.Err() != nil {
		result.clientDisconnect = true
	} else {
		c.Status(resp.StatusCode)
		c.Writer.WriteHeaderNow()
	}
	// A pending Read must unblock on stream cancellation or drain expiry.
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
			var writeErr error
			if disconnect != nil && clientCtx.Err() != nil {
				result.clientDisconnect = true
			}
			if !result.clientDisconnect {
				var written int
				written, writeErr = c.Writer.Write(buf[:n])
				if writeErr == nil && written != n {
					writeErr = io.ErrShortWrite
				}
			}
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
				if disconnect == nil {
					return result, writeErr
				}
				disconnect()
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
			if !stream && !oversized && readErr == io.EOF && ctx.Err() == nil {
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
