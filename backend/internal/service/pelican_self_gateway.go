package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/tidwall/gjson"
)

type pelicanTargetKey struct{}
type pelicanTarget struct{ user, key, group int64 }

// Like OAuth app bindings, this unique value identifies a billing row. It is
// deliberately not a bearer secret and cannot authorize an external request.
func pelicanLocator(uid, gid int64) string {
	return fmt.Sprintf("app:pelican:%d:%d", uid, gid)
}

// IsPelicanSelfKey recognizes only this owner's canonical locator. The original
// group may already be gone when the owner releases the key.
func IsPelicanSelfKey(key string, uid int64) bool {
	gid, err := strconv.ParseInt(key[strings.LastIndexByte(key, ':')+1:], 10, 64)
	return err == nil && gid > 0 && uid > 0 && key == pelicanLocator(uid, gid)
}

func pelicanBillingOwner(k *APIKey, uid, gid int64) bool {
	return k != nil && k.UserID == uid && k.TeamID == nil && k.GroupID != nil && *k.GroupID == gid &&
		k.Key == pelicanLocator(uid, gid) && len(k.ConfiguredGroupIDs()) == 1 && k.ConfiguredGroupIDs()[0] == gid &&
		k.IsActive() && !k.IsExpired() && !k.IsQuotaExhausted()
}

// Called after consent only. The unique locator also handles simultaneous first submissions.
func (s *APIKeyService) pelicanBillingKey(ctx context.Context, uid int64, group *Group) (*APIKey, error) {
	locator := pelicanLocator(uid, group.ID)
	k, err := s.apiKeyRepo.GetByKey(ctx, locator)
	if errors.Is(err, ErrAPIKeyNotFound) {
		if err = s.checkAPIKeyCreateLimits(ctx, uid); err != nil {
			return nil, err
		}
		k = &APIKey{Key: locator, Name: "鹈鹕测智 · " + group.Name, UserID: uid, GroupID: &group.ID, Status: StatusActive}
		err = s.apiKeyRepo.Create(ctx, k)
		if errors.Is(err, ErrAPIKeyExists) {
			k, err = s.apiKeyRepo.GetByKey(ctx, locator)
		}
	}
	if err != nil {
		return nil, err
	}
	if !pelicanBillingOwner(k, uid, group.ID) {
		return nil, errPelicanAccess
	}
	return k, nil
}

func (s *APIKeyService) pelicanSelfCredential(ctx context.Context, locator string) (*APIKey, error) {
	target, ok := ctx.Value(pelicanTargetKey{}).(pelicanTarget)
	if !ok || target.user <= 0 || target.key <= 0 || target.group <= 0 || locator != pelicanLocator(target.user, target.group) {
		return nil, ErrAPIKeyNotFound
	}
	k, err := s.getByKeyUncached(ctx, locator)
	if err != nil {
		return nil, err
	}
	if k.ID != target.key || !pelicanBillingOwner(k, target.user, target.group) {
		return nil, ErrAPIKeyNotFound
	}
	return s.validateSiteKey(ctx, k)
}

// Only this process can set the intended personal route. Recheck against the
// authenticated key before normal admission so a rebind cannot bill a different group.
func PelicanSelfTarget(ctx context.Context, key *APIKey) (int64, bool) {
	target, ok := ctx.Value(pelicanTargetKey{}).(pelicanTarget)
	if !ok {
		return 0, false
	}
	if key == nil || key.ID != target.key || !pelicanBillingOwner(key, target.user, target.group) {
		return 0, true
	}
	return target.group, true
}

func (s *PelicanSelfTestService) run(router http.Handler, ip string, key *APIKey, b *PelicanSelfBatch, sample PelicanSelfSample) {
	start := time.Now()
	body, code := "", "interrupted"
	defer func() {
		if recover() != nil {
			code = "interrupted"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.repo.Finish(ctx, sample.ID, body, code, time.Since(start).Milliseconds()); err != nil {
			logger.LegacyPrintf("service.pelican_self", "save sample %d failed: %v", sample.ID, err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), pelicanGroupTestRunTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, ctxkey.ClientRequestID, sample.RequestID)
	ctx = context.WithValue(ctx, pelicanTargetKey{}, pelicanTarget{b.UserID, b.KeyID, b.GroupID})
	path := "/v1/responses"
	payload := createPelicanOpenAIPayload(b.ModelID, true, b.Question.ActualPrompt, b.Effort)
	if b.MaxTokens != 0 {
		path = "/v1/messages"
		payload = map[string]any{"model": b.ModelID, "max_tokens": b.MaxTokens, "stream": true,
			"messages":      []map[string]string{{"role": "user", "content": b.Question.ActualPrompt}},
			"output_config": map[string]string{"effort": b.Effort},
		}
		if claude.SupportsAdaptiveThinking(b.ModelID) {
			payload["thinking"] = map[string]string{"type": "adaptive"}
		}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://panel.internal"+path, bytes.NewReader(data))
	if err != nil {
		return
	}
	req.RemoteAddr = net.JoinHostPort(ip, "0")
	req.Header.Set("Authorization", "Bearer "+key.Key)
	req.Header.Set("User-Agent", "Sub2API-Pelican-Self-Test")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	w := &pelicanSelfStream{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	router.ServeHTTP(w, req)
	switch {
	case w.failure != "":
		code = w.failure
	case ctx.Err() != nil:
		code = "timeout"
	case w.Code == http.StatusTooManyRequests:
		code = "rate_limit"
	case w.Code == http.StatusPaymentRequired || gjson.GetBytes(w.Body.Bytes(), "error.type").String() == "INSUFFICIENT_BALANCE":
		code = "balance"
	case w.Code == 401 || w.Code == 403:
		code = "denied"
	case w.Code < 200 || w.Code >= 300:
		code = "gateway"
	default:
		body, code = w.result()
	}
}

// Only self tests receive raw gateway SSE. Keep one partial line and the artwork,
// not the entire sequence of metadata, reasoning, and repeated snapshots.
type pelicanSelfStream struct {
	*httptest.ResponseRecorder
	cancel   context.CancelFunc
	line     []byte
	text     strings.Builder
	complete bool
	failure  string
}

func (w *pelicanSelfStream) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *pelicanSelfStream) Write(p []byte) (int, error) {
	n := len(p)
	if w.Code < 200 || w.Code >= 300 {
		// Retain only enough of a gateway error to classify a balance rejection.
		_, _ = w.Body.Write(p[:min(n, (64<<10)-w.Body.Len())])
		return n, nil
	}
	for len(p) > 0 {
		part, rest, newline := bytes.Cut(p, []byte{'\n'})
		// Bound a single unterminated data line, including JSON-escaped artwork.
		if len(w.line)+len(part) > 16<<20 {
			w.failure = "event_too_large"
		} else if !newline {
			w.line = append(w.line, part...)
			break
		} else {
			if len(w.line) != 0 {
				part = append(w.line, part...)
				w.line = w.line[:0]
			}
			w.consume(part)
		}
		// A failed terminal event can still be followed by usage data for the gateway.
		if w.failure == "incomplete" {
			return n, nil
		}
		if w.failure != "" {
			w.cancel()
			return n - len(p), io.ErrShortWrite
		}
		p = rest
	}
	return n, nil
}

func (w *pelicanSelfStream) add(s string) {
	if w.text.Len()+len(s) > 2<<20 {
		w.failure = "too_large"
		return
	}
	_, _ = w.text.WriteString(s)
}

func (w *pelicanSelfStream) consume(line []byte) {
	raw, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok || w.failure != "" {
		return
	}
	raw = bytes.TrimSpace(raw)
	switch gjson.GetBytes(raw, "type").String() {
	case "error", "response.failed", "response.incomplete":
		w.failure = "incomplete"
	case "response.output_text.delta":
		w.add(gjson.GetBytes(raw, "delta").String())
	case "response.completed":
		if status := gjson.GetBytes(raw, "response.status").String(); status != "" && status != "completed" {
			w.failure = "incomplete"
			return
		}
		w.complete = true
		if w.text.Len() == 0 {
			for _, part := range gjson.GetBytes(raw, "response.output").Array() {
				if part.Get("type").String() != "message" {
					continue
				}
				for _, c := range part.Get("content").Array() {
					if c.Get("type").String() == "output_text" {
						w.add(c.Get("text").String())
					}
				}
			}
		}
	case "content_block_delta":
		if gjson.GetBytes(raw, "delta.type").String() == "text_delta" {
			w.add(gjson.GetBytes(raw, "delta.text").String())
		}
	case "message_delta":
		if stop := gjson.GetBytes(raw, "delta.stop_reason").String(); stop != "" && stop != "end_turn" && stop != "stop_sequence" {
			w.failure = "incomplete"
		}
	case "message_stop":
		w.complete = true
	}
}

func (w *pelicanSelfStream) result() (string, string) {
	w.consume(w.line)
	w.line = nil
	if w.failure != "" {
		return "", w.failure
	}
	if !w.complete {
		return "", "incomplete"
	}
	text := w.text.String()
	if !pelicanHTMLPattern.MatchString(text) {
		return "", "no_artwork"
	}
	if pelicanCompleteArtworkError(text) != "" {
		return "", "incomplete"
	}
	return text, ""
}
