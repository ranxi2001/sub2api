package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// upstreamRouteSentKey marks a request that already follows its route. The value
// is the protocol it speaks, which a custom address no longer shows.
type upstreamRouteSentKey struct{}

// sendUpstreamRoute applies the account's matched route to a finished upstream
// request: it converts Claude Messages for Gemini upstreams, then sets the
// custom address and credential. Without a route it only calls send.
func sendUpstreamRoute(account *Account, req *http.Request, cfg *config.Config, validateURL func(string) (string, error), send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if account == nil || account.upstreamRoute == nil || req.Context().Value(upstreamRouteSentKey{}) != nil {
		return send(req)
	}
	route := account.upstreamRoute
	convert := route.To == APIProtocolGemini && strings.HasSuffix(req.URL.Path, "/messages")
	model, stream := "", false
	if convert {
		body, err := requestBodyBytes(req)
		if err != nil {
			return nil, err
		}
		model, stream = gjson.GetBytes(body, "model").String(), gjson.GetBytes(body, "stream").Bool()
		if req, err = geminiRequestFromClaude(req, account, body, model, stream, validateURL); err != nil {
			var invalid *upstreamRouteRequestError
			if errors.As(err, &invalid) {
				return syntheticResponse(http.StatusBadRequest, nil, claudeErrorBody(invalid.Error())), nil
			}
			return nil, err
		}
	}
	req = req.WithContext(context.WithValue(keepRewritable(req), upstreamRouteSentKey{}, failoverProtocol(req)))
	recordRoutedUpstreamEndpoint(req)
	if err := route.rewrite(req, account.GetCredential("api_key"), validateURL); err != nil {
		return nil, err
	}
	resp, err := send(req)
	if err != nil {
		hideRequestQuery(err)
		return resp, err
	}
	if !convert || resp.StatusCode >= http.StatusBadRequest {
		return resp, nil
	}
	if stream {
		return claudeStreamFromGemini(req.Context(), resp, model), nil
	}
	return claudeResponseFromGemini(resp, model, resolveUpstreamResponseReadLimit(cfg))
}

// hideRequestQuery drops the query from the address that a failed request puts
// into its error. The query may hold the account's key, and error texts reach
// logs, account tests and customers.
func hideRequestQuery(err error) {
	var failed *url.Error
	if errors.As(err, &failed) {
		failed.URL = safeUpstreamURL(failed.URL)
	}
}

// upstreamRouteRequestError is a request the target format cannot express.
type upstreamRouteRequestError struct{ error }

func requestBodyBytes(req *http.Request) ([]byte, error) {
	if req.GetBody == nil {
		return nil, errors.New("upstream request body cannot be read twice")
	}
	reader, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	return io.ReadAll(reader)
}

// rewrite sets the route's own address and credential style, if any.
func (r *UpstreamRoute) rewrite(req *http.Request, apiKey string, validateURL func(string) (string, error)) error {
	if r.URL != "" {
		target, err := r.customURL(req)
		if err != nil {
			return err
		}
		if _, err := validateURL(target.Scheme + "://" + target.Host); err != nil {
			return err
		}
		req.URL, req.Host = target, ""
	}
	if r.Auth == "" {
		return nil
	}
	for _, name := range []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key", "Api-Key"} {
		for key := range req.Header { // Some builders keep the original casing.
			if strings.EqualFold(key, name) {
				delete(req.Header, key)
			}
		}
	}
	query := req.URL.Query()
	if query.Has("key") {
		query.Del("key")
		req.URL.RawQuery = query.Encode()
	}
	switch r.Auth {
	case upstreamAuthBearer:
		req.Header.Set("Authorization", "Bearer "+apiKey)
	case upstreamAuthQuery:
		query.Set("key", apiKey)
		req.URL.RawQuery = query.Encode()
	default:
		req.Header.Set(r.Auth, apiKey)
	}
	return nil
}

func (r *UpstreamRoute) customURL(req *http.Request) (*url.URL, error) {
	model := r.model
	if strings.Contains(r.URL, "{model}") && strings.HasPrefix(req.Header.Get("Content-Type"), "application/json") {
		if body, err := requestBodyBytes(req); err == nil {
			if name := gjson.GetBytes(body, "model").String(); name != "" {
				model = name
			}
		}
	}
	raw := strings.ReplaceAll(r.URL, "{model}", url.PathEscape(model))
	streaming := strings.HasSuffix(req.URL.Path, ":streamGenerateContent")
	if streaming {
		raw = strings.Replace(raw, ":generateContent", ":streamGenerateContent", 1)
	}
	if strings.HasPrefix(raw, "/") {
		base := r.base
		if base == "" {
			base = req.URL.Scheme + "://" + req.URL.Host
		}
		raw = base + raw
	}
	target, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if query := target.Query(); streaming && !query.Has("alt") {
		query.Set("alt", "sse")
		target.RawQuery = query.Encode()
	}
	return target, nil
}

func geminiRequestFromClaude(source *http.Request, account *Account, body []byte, model string, stream bool, validateURL func(string) (string, error)) (*http.Request, error) {
	payload, err := convertClaudeMessagesToGeminiRequest(body, model, true)
	if err != nil {
		return nil, &upstreamRouteRequestError{err}
	}
	payload = ensureGeminiFunctionCallThoughtSignatures(payload)
	payload = applyGeminiCompatThinkingConfig(payload, body, model, stream && claudeRequestEnablesThinking(body))
	payload = normalizeGeminiRequestForAIStudio(payload)
	base, err := validateURL(trimAPIVersion(account.GetCredential("base_url")))
	if err != nil {
		return nil, err
	}
	action := "generateContent"
	if stream {
		action = "streamGenerateContent"
	}
	target, err := buildGeminiAIStudioModelActionURL(base, model, action, stream)
	if err != nil {
		return nil, &upstreamRouteRequestError{err}
	}
	req, err := http.NewRequestWithContext(source.Context(), http.MethodPost, target, bytes.NewReader(payload)) //nolint:gosec // G704: the base URL passed the upstream address check and the model is escaped
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", account.GetCredential("api_key"))
	account.ApplyHeaderOverridesWithContext(source.Context(), req.Header)
	return req, nil
}

func claudeErrorBody(message string) []byte {
	body, _ := json.Marshal(map[string]any{
		"type": "error", "error": map[string]string{"type": "invalid_request_error", "message": message},
	})
	return body
}

func claudeResponseFromGemini(resp *http.Response, model string, limit int64) (*http.Response, error) {
	defer func() { _ = resp.Body.Close() }()
	body, err := readLimitedBody(resp.Body, limit)
	if err != nil {
		return nil, err
	}
	unwrapped, err := unwrapGeminiResponse(body)
	if err != nil {
		return nil, err
	}
	var parsed map[string]any
	if err := json.Unmarshal(unwrapped, &parsed); err != nil {
		return nil, errors.New("upstream did not return a Gemini response")
	}
	message, _ := convertGeminiToClaudeMessage(parsed, model, unwrapped, false)
	converted, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	return syntheticResponse(resp.StatusCode, resp.Header, converted), nil
}

// claudeStreamFromGemini runs the gateway's own Gemini to Claude stream
// renderer against a pipe, so the caller reads an ordinary Messages stream.
func claudeStreamFromGemini(ctx context.Context, resp *http.Response, model string) *http.Response {
	reader, writer := io.Pipe()
	out := syntheticResponse(resp.StatusCode, resp.Header, nil)
	out.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
	out.ContentLength = -1
	out.Body = &convertedStream{PipeReader: reader, upstream: resp.Body}
	c := &gin.Context{Request: (&http.Request{Header: http.Header{}}).WithContext(ctx), Writer: &pipeResponseWriter{writer: writer, header: http.Header{}}}
	go func() {
		_, err := (&GeminiMessagesCompatService{}).handleStreamingResponse(c, resp, time.Now(), model)
		_ = writer.CloseWithError(err) // nil becomes io.EOF.
	}()
	return out
}

// convertedStream closes the upstream together with the converted stream. That
// also ends the converter, which may be waiting for the upstream.
type convertedStream struct {
	*io.PipeReader
	upstream io.Closer
}

func (s *convertedStream) Close() error {
	_ = s.PipeReader.Close()
	return s.upstream.Close()
}

// pipeResponseWriter lets a renderer that writes to a client write to a pipe.
type pipeResponseWriter struct {
	writer *io.PipeWriter
	header http.Header
}

func (w *pipeResponseWriter) Header() http.Header               { return w.header }
func (w *pipeResponseWriter) WriteHeader(int)                   {}
func (w *pipeResponseWriter) WriteHeaderNow()                   {}
func (w *pipeResponseWriter) Write(p []byte) (int, error)       { return w.writer.Write(p) }
func (w *pipeResponseWriter) WriteString(s string) (int, error) { return w.writer.Write([]byte(s)) }
func (w *pipeResponseWriter) Status() int                       { return http.StatusOK }
func (w *pipeResponseWriter) Size() int                         { return -1 }
func (w *pipeResponseWriter) Written() bool                     { return false }
func (w *pipeResponseWriter) Flush()                            {}
func (w *pipeResponseWriter) CloseNotify() <-chan bool          { return make(chan bool) }
func (w *pipeResponseWriter) Pusher() http.Pusher               { return nil }
func (w *pipeResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, http.ErrNotSupported
}
