package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// firstOutputHoldLimit caps how much of a silent stream is kept in memory. A
// stream that sends this much is not silent.
const firstOutputHoldLimit = 256 * 1024

// firstOutputTimeoutError means the upstream accepted the connection but sent
// no output in time. It is deliberately not a net.Error: the generic timeout
// handling would treat it as a transport problem.
type firstOutputTimeoutError struct {
	limit time.Duration
	model string
}

func (e *firstOutputTimeoutError) Error() string {
	return fmt.Sprintf("upstream sent no output within %s", e.limit)
}

// firstOutputTimeoutFailover turns a first-output timeout into a failover
// error. It returns nil for every other error.
func firstOutputTimeoutFailover(ctx context.Context, c *gin.Context, account *Account, limits *RateLimitService, err error) error {
	var timeout *firstOutputTimeoutError
	if !errors.As(err, &timeout) {
		return nil
	}
	message := timeout.Error()
	setOpsUpstreamError(c, 0, message, "")
	event := OpsUpstreamErrorEvent{
		Platform:    account.Platform,
		AccountID:   account.ID,
		AccountName: account.Name,
		Kind:        "request_error",
		Message:     message,
	}
	event.ProxyID, event.ProxyName = runtimeProxyErrorAttribution(account, err)
	appendOpsUpstreamError(c, event)
	if limits != nil {
		limits.HandleStreamTimeout(ctx, account, timeout.model)
	}
	return &UpstreamFailoverError{
		StatusCode:   http.StatusGatewayTimeout,
		Reason:       FirstOutputTimeoutReason,
		ResponseBody: []byte(`{"error":{"type":"upstream_error","message":"Upstream did not start answering in time"}}`),
	}
}

// failoverRequest is what an outgoing generation request says about itself.
type failoverRequest struct {
	protocol   string
	model      string
	stream     bool
	highEffort bool
	// slowStart marks requests whose first output is the finished result.
	slowStart bool
}

const (
	failoverProtocolResponses = "responses"
	failoverProtocolChat      = "chat"
	failoverProtocolMessages  = "messages"
	failoverProtocolGemini    = "gemini"
)

func failoverProtocol(req *http.Request) string {
	if req.Method != http.MethodPost || req.URL == nil {
		return ""
	}
	if protocol, routed := req.Context().Value(upstreamRouteSentKey{}).(string); routed {
		return protocol
	}
	path := strings.TrimRight(req.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/responses"):
		return failoverProtocolResponses
	case strings.HasSuffix(path, "/chat/completions"):
		return failoverProtocolChat
	case strings.HasSuffix(path, "/messages"):
		return failoverProtocolMessages
	case strings.HasSuffix(path, ":streamGenerateContent"), strings.HasSuffix(path, ":generateContent"), strings.HasSuffix(path, "/interactions"):
		return failoverProtocolGemini
	default:
		return ""
	}
}

func readFailoverRequest(req *http.Request, protocol string, body []byte) failoverRequest {
	// One pass over the top level: the conversation next to these fields can be
	// several megabytes long.
	fields := make(map[string]gjson.Result)
	parseRawJSONView(body).ForEach(func(name, value gjson.Result) bool {
		switch name.String() {
		case "stream", "model", "reasoning", "reasoning_effort", "output_config", "generationConfig", "generation_config", "thinking":
			fields[strings.Clone(name.String())] = value
		}
		return true
	})
	request := failoverRequest{protocol: protocol, stream: fields["stream"].Bool() || strings.HasSuffix(req.URL.Path, ":streamGenerateContent")}
	if !request.stream {
		return request
	}
	// The view shares memory with the body, which must not be kept alive.
	request.model = strings.Clone(fields["model"].String())
	if _, name, found := strings.Cut(req.URL.Path, "/models/"); found && request.model == "" {
		request.model, _, _ = strings.Cut(name, ":")
	}
	request.slowStart = OpenAIImageGenerationIntentFromContext(req.Context()) ||
		isOpenAIImageGenerationModel(request.model) || isGeminiImageOutputModel(request.model) ||
		(protocol == failoverProtocolGemini && geminiRequestAsksForImageOutput(body)) ||
		// Compaction answers only once the whole history is processed.
		(protocol == failoverProtocolResponses && bytes.Contains(body, compactionTriggerToken) && compactionTriggerIsLastInputItem(body))
	request.highEffort = wantsHighEffort(protocol, request.model, fields)
	return request
}

// wantsHighEffort recognizes requests that may think silently for a long time.
func wantsHighEffort(protocol, model string, fields map[string]gjson.Result) bool {
	level := ""
	for _, value := range []gjson.Result{
		fields["reasoning"].Get("effort"),
		fields["reasoning_effort"],
		fields["output_config"].Get("effort"),
		fields["generationConfig"].Get("thinkingConfig.thinkingLevel"),
		fields["generation_config"].Get("thinking_level"),
	} {
		if level = strings.ToLower(value.String()); level != "" {
			break
		}
	}
	switch level {
	case "high", "xhigh", "max", "ultra":
		return true
	case "":
	default:
		return false
	}
	// Pro models think at full depth unless told otherwise.
	if slices.Contains(strings.Split(strings.ToLower(model), "-"), "pro") {
		return true
	}
	thinking := fields["thinking"].Get("type").String()
	return protocol == failoverProtocolMessages && (thinking == "enabled" || thinking == "adaptive")
}

// sendWithFailover sends one upstream generation request under the failover
// rules of its customer request. It may replace the session ID, and it gives up
// on a stream that stays silent for too long.
//
// Only use it where a failed send becomes an UpstreamFailoverError.
func sendWithFailover(req *http.Request, account *Account, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if req == nil || account == nil {
		return send(req)
	}
	ctx := req.Context()
	state := RequestFailoverFromContext(ctx)
	turn := state.currentTurn()
	protocol := failoverProtocol(req)
	if turn == nil || turn.account.ID != account.ID || protocol == "" {
		return send(req)
	}
	body := peekRequestBody(req)
	seed, renewed := state.upstreamSession(ctx, turn)
	if seed != "" {
		req = renewUpstreamSession(req, protocol, body, seed, turn.choice.conversation)
	}
	request := readFailoverRequest(req, protocol, body)
	var resp *http.Response
	var err error
	if guarded, _ := req.Context().Value(apiKeyGroupAttemptContextKey{}).(bool); guarded {
		// The group window owns pre-output cancellation. Let the protocol parser
		// observe progressive usage instead of hiding it in transport read-ahead.
		resp, err = send(req)
	} else {
		resp, err = sendUntilFirstOutput(req, state, turn, request, send)
	}
	// Remember ambiguous resets before protocol handlers normalize them to
	// a 502 indistinguishable from an explicit relay rejection.
	answered := err == nil && resp != nil && resp.StatusCode < http.StatusBadRequest
	if answered || isOpenAIUpstreamConnectionResetError(err) {
		state.finishSessionRetry(context.WithoutCancel(ctx), turn, seed, renewed, answered)
	}
	return resp, err
}

// peekRequestBody returns a copy of a plain, replayable body, or nil.
func peekRequestBody(req *http.Request) []byte {
	if req.GetBody == nil || req.Header.Get("Content-Encoding") != "" {
		return nil
	}
	reader, err := req.GetBody()
	if err != nil {
		return nil
	}
	defer func() { _ = reader.Close() }()
	var body bytes.Buffer
	if req.ContentLength > 0 {
		body.Grow(int(req.ContentLength) + bytes.MinRead)
	}
	if _, err := body.ReadFrom(reader); err != nil {
		return nil
	}
	return body.Bytes()
}

func sendUntilFirstOutput(req *http.Request, state *RequestFailover, turn *failoverTurn, request failoverRequest, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	parent := req.Context()
	limit := state.firstOutputLimit(parent, turn, request)
	if limit <= 0 {
		return send(req)
	}

	ctx, cancel := context.WithCancel(parent)
	// Whoever settles first decides: the timer gives up, or the output arrives.
	var settled atomic.Bool
	timer := time.AfterFunc(limit, func() {
		if state.canMoveOn(parent, turn) && settled.CompareAndSwap(false, true) {
			cancel()
		}
	})
	defer timer.Stop()
	giveUp := func(resp *http.Response) (*http.Response, error) {
		cancel()
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, &firstOutputTimeoutError{limit: limit, model: request.model}
	}

	resp, err := send(req.Clone(ctx))
	if err != nil || resp == nil || resp.Body == nil {
		if !settled.CompareAndSwap(false, true) {
			return giveUp(resp)
		}
		cancel()
		return resp, err
	}
	// The Responses relay already restarts streams that fail this early. The
	// others forward the opening event at once, after which nothing can be done.
	relayRestarts := request.protocol == failoverProtocolResponses
	stream := &firstOutputBody{source: resp.Body, cancel: cancel, keepOpening: relayRestarts}
	if resp.StatusCode < http.StatusBadRequest && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		stopPing := state.pinger.start()
		stream.waitForOutput()
		stopPing()
	}
	if !settled.CompareAndSwap(false, true) {
		return giveUp(resp)
	}
	// A broken stream is still an accepted response. Pass the buffered
	// opening and the original read error to the protocol's stream handler.
	resp.Body = stream
	return resp, nil
}

// firstOutputBody reads ahead until the first real output and then replays what
// it read.
type firstOutputBody struct {
	source io.ReadCloser
	cancel context.CancelFunc
	held   []byte
	err    error
	// started is set once the answer itself began.
	started bool
	// keepOpening replays the opening events even if an error follows them.
	keepOpening bool
	eventStart  int
}

func (b *firstOutputBody) waitForOutput() {
	chunk := make([]byte, 4096)
	checked := 0
	for !b.started && b.err == nil && len(b.held) < firstOutputHoldLimit {
		n, err := b.source.Read(chunk)
		b.held = append(b.held, chunk[:n]...)
		b.err = err
		for !b.started {
			end := bytes.IndexByte(b.held[checked:], '\n')
			if end < 0 {
				break
			}
			line := bytes.TrimSpace(b.held[checked : checked+end])
			checked += end + 1
			if len(line) == 0 {
				b.eventStart = checked
				continue
			}
			b.inspect(line)
		}
	}
}

func (b *firstOutputBody) inspect(line []byte) {
	name, value, found := bytes.Cut(line, []byte(":"))
	switch {
	case !found:
		b.started = true // Not an event stream after all.
	case len(name) == 0: // Comment.
	case string(name) == "event" || string(name) == "id" || string(name) == "retry":
	case string(name) == "data":
		value = bytes.TrimSpace(value)
		if len(value) == 0 {
			return
		}
		b.started = streamEventHasOutput(value)
		// An error instead of an answer: without the opening events the relay can
		// still tell that the customer has received nothing.
		if b.started && !b.keepOpening && isStreamErrorEvent(value) {
			b.held = b.held[b.eventStart:]
		}
	default:
		b.started = true
	}
}

func (b *firstOutputBody) Read(p []byte) (int, error) {
	if len(b.held) > 0 {
		n := copy(p, b.held)
		if b.held = b.held[n:]; len(b.held) == 0 {
			b.held = nil
		}
		return n, nil
	}
	if b.err != nil {
		return 0, b.err
	}
	return b.source.Read(p)
}

func (b *firstOutputBody) Close() error {
	err := b.source.Close()
	b.cancel()
	return err
}

// streamEventHasOutput tells an answer from the events that only announce one.
// Unknown events count as output, so a new event type can never cause a
// needless switch.
func streamEventHasOutput(data []byte) bool {
	event := gjson.ParseBytes(data)
	if !event.IsObject() {
		return true
	}
	if kind := event.Get("type").String(); kind != "" {
		return kind != "ping" && kind != "message_start" && !openAIStreamEventIsMetadata(kind)
	}
	choices := event.Get("choices")
	if !choices.IsArray() || event.Get("error").Exists() {
		return true
	}
	// Chat completions often open with a chunk that carries only the role.
	output := false
	choices.ForEach(func(_, choice gjson.Result) bool {
		output = choice.Get("finish_reason").String() != ""
		choice.Get("delta").ForEach(func(field, value gjson.Result) bool {
			if field.String() != "role" && value.Type != gjson.Null && value.String() != "" && value.Raw != "[]" && value.Raw != "{}" {
				output = true
			}
			return !output
		})
		return !output
	})
	return output
}

func isStreamErrorEvent(data []byte) bool {
	event := gjson.ParseBytes(data)
	return event.Get("type").String() == "error" || (event.Get("error").IsObject() && !event.Get("choices").Exists())
}

// renewUpstreamSession makes the relay treat the request as a new session. The
// same seed always produces the same IDs, so a conversation can stay on its new
// session. The original request is left alone.
func renewUpstreamSession(req *http.Request, protocol string, body []byte, seed, conversation string) *http.Request {
	renewedIDs := make(map[string]string)
	renew := func(id string) string {
		if renewedIDs[id] == "" {
			renewedIDs[id] = deriveStableUUIDv4("renewed-session:" + seed + ":" + id)
		}
		return renewedIDs[id]
	}
	req = req.Clone(req.Context())
	for name, values := range req.Header {
		if isSessionHeader(name) && len(values) > 0 && strings.TrimSpace(values[0]) != "" {
			req.Header[name] = []string{renew(strings.TrimSpace(values[0]))}
		}
	}

	changed := body
	switch protocol {
	case failoverProtocolResponses, failoverProtocolChat:
		if key := gjson.GetBytes(body, "prompt_cache_key").String(); key != "" {
			if next, err := sjson.SetBytes(body, "prompt_cache_key", renew(key)); err == nil {
				changed = next
			}
		}
		if len(renewedIDs) == 0 {
			// Without an ID the relay recognizes the conversation by its content.
			// An explicit ID wins over that. Some proxies drop header names with an
			// underscore, so send both spellings.
			id := renew("conversation:" + conversation)
			req.Header["session_id"] = []string{id}
			req.Header["X-Session-Id"] = []string{id}
		}
	case failoverProtocolMessages:
		userID := gjson.GetBytes(body, "metadata.user_id").String()
		if parsed := ParseMetadataUserID(userID); parsed != nil {
			next := strings.Replace(userID, parsed.SessionID, renew(parsed.SessionID), 1)
			if replaced, err := sjson.SetBytes(body, "metadata.user_id", next); err == nil {
				changed = replaced
			}
		}
	}
	// Clients repeat the session ID in other headers.
	for name, values := range req.Header {
		if len(values) == 1 && renewedIDs[values[0]] != "" {
			req.Header[name] = []string{renewedIDs[values[0]]}
		}
	}
	if len(body) > 0 && !bytes.Equal(changed, body) {
		req.Body = io.NopCloser(bytes.NewReader(changed))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(changed)), nil }
		req.ContentLength = int64(len(changed))
	}
	return req
}

func isSessionHeader(name string) bool {
	return strings.EqualFold(name, "X-Claude-Code-Session-Id") ||
		slices.ContainsFunc(explicitOpenAIHeaderSessionNames, func(header string) bool { return strings.EqualFold(header, name) })
}
