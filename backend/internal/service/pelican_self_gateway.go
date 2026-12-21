package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	w := &pelicanRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	router.ServeHTTP(w, req)
	switch {
	case w.overflow:
		code = "too_large"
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
		body, code = pelicanSelfOutput(w.Body.String())
	}
}

// Require a terminal event. Partial output, thinking, diagnostics and upstream
// metadata must never be published, even when a partial answer contains SVG.
func pelicanSelfOutput(raw string) (string, string) {
	var text strings.Builder
	complete := false
	for line := range strings.SplitSeq(raw, "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		e := gjson.Parse(strings.TrimSpace(line[5:]))
		switch e.Get("type").String() {
		case "error", "response.failed", "response.incomplete":
			return "", "incomplete"
		case "response.output_text.delta":
			_, _ = text.WriteString(e.Get("delta").String())
		case "response.completed":
			if status := e.Get("response.status").String(); status != "" && status != "completed" {
				return "", "incomplete"
			}
			complete = true
			if text.Len() == 0 {
				for _, part := range e.Get("response.output").Array() {
					if part.Get("type").String() != "message" {
						continue
					}
					for _, c := range part.Get("content").Array() {
						if c.Get("type").String() == "output_text" {
							_, _ = text.WriteString(c.Get("text").String())
						}
					}
				}
			}
		case "content_block_delta":
			if e.Get("delta.type").String() == "text_delta" {
				_, _ = text.WriteString(e.Get("delta.text").String())
			}
		case "message_delta":
			if stop := e.Get("delta.stop_reason").String(); stop != "" && stop != "end_turn" && stop != "stop_sequence" {
				return "", "incomplete"
			}
		case "message_stop":
			complete = true
		}
	}
	if !complete {
		return "", "incomplete"
	}
	if text.Len() > 2<<20 {
		return "", "too_large"
	}
	if !pelicanHTMLPattern.MatchString(text.String()) {
		return "", "no_artwork"
	}
	return text.String(), ""
}
