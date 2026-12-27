package service

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/tidwall/gjson"
)

const CodexVideoReadProbeKey = "codex_video_read_probe"

type videoReadProbeStore interface {
	ListDueVideoReadProbes(ctx context.Context, now time.Time) ([]int64, error)
	SaveVideoReadProbe(ctx context.Context, account *Account, result map[string]any) error
}

func (a *Account) AutoProbeCodexVideoRead() bool {
	return a != nil && a.Platform == PlatformOpenAI && a.Type == AccountTypeAPIKey &&
		!a.IsShadow() && a.Extra[CodexVideoReadBridgeExtraKey] == "auto"
}

func (s *AccountTestService) runDueVideoReadProbes(ctx context.Context, now time.Time) {
	if s == nil {
		return
	}
	store, ok := s.accountRepo.(videoReadProbeStore)
	if !ok {
		return
	}
	// A slow upstream must not delay the next minute's scheduled tests.
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	ids, err := store.ListDueVideoReadProbes(ctx, now)
	if err != nil {
		slog.Warn("video_read_probe_list_failed", "err", err)
		return
	}
	s.runVideoReadProbes(ctx, ids)
}

func (s *AccountTestService) runVideoReadProbes(ctx context.Context, ids []int64) {
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.ProbeCodexVideoRead(ctx, id, false); err != nil {
			slog.Warn("video_read_probe_failed", "account_id", id, "err", err)
		}
	}
}

// ScheduleVideoReadProbes runs after the admin transaction commits. Let the
// periodic runner pick up the remainder of large imports.
func (s *AccountTestService) ScheduleVideoReadProbes(ids ...int64) {
	if s == nil || len(ids) == 0 {
		return
	}
	go func() {
		defer func() {
			if recover() != nil {
				slog.Error("video_read_probe_panic")
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		s.runVideoReadProbes(ctx, ids)
	}()
}

// A manual check can preview a saved account before opting in. Only auto
// accounts persist observations or use them for scheduling.
func (s *AccountTestService) ProbeCodexVideoRead(ctx context.Context, id int64, manual bool) (map[string]any, error) {
	if s == nil || s.accountRepo == nil || s.openaiGatewayService == nil || s.openaiGatewayService.httpUpstream == nil {
		return nil, infraerrors.InternalServer("VIDEO_PROBE_UNAVAILABLE", "Video read checks unavailable")
	}
	if _, busy := s.videoReadProbes.LoadOrStore(id, struct{}{}); busy {
		if !manual {
			return nil, nil
		}
		return nil, infraerrors.Conflict("VIDEO_PROBE_BUSY", "A video read check is already running")
	}
	defer s.videoReadProbes.Delete(id)
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || a.IsShadow() {
		if !manual {
			return nil, nil
		}
		return nil, infraerrors.BadRequest("VIDEO_PROBE_ACCOUNT", "An OpenAI API key account is required")
	}
	previous, _ := a.Extra[CodexVideoReadProbeKey].(map[string]any)
	if !manual && (!a.AutoProbeCodexVideoRead() || a.Status != StatusActive || parseExtraInt(previous["next_at"]) > int(time.Now().Unix())) {
		return nil, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	supported, status, failure := s.openaiGatewayService.checkVideoReadEndpoint(probeCtx, a)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	now := time.Now()
	result := map[string]any{"checked_at": now.Unix(), "next_at": now.Add(24 * time.Hour).Unix(), "http_status": status}
	if failure == "" {
		result["supported"] = supported
	} else {
		result["error"] = failure
		if failure != "configuration" {
			result["next_at"] = now.Add(30 * time.Minute).Unix()
		}
		if failure == "network" || status == http.StatusTooManyRequests || status >= 500 {
			if last, ok := previous["supported"].(bool); ok {
				result["supported"] = last
			}
		}
	}
	if a.AutoProbeCodexVideoRead() {
		store, ok := s.accountRepo.(videoReadProbeStore)
		if !ok {
			return nil, infraerrors.InternalServer("VIDEO_PROBE_STORE", "Video read probe storage unavailable")
		}
		if err := store.SaveVideoReadProbe(ctx, a, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// Only the staging handler's specific missing-multipart response is positive
// evidence. A generic Files API, CORS preflight or model listing is insufficient.
func (s *OpenAIGatewayService) checkVideoReadEndpoint(ctx context.Context, a *Account) (bool, int, string) {
	filesURL, _, err := s.resolveOpenAIAPIKeyVideoReadURLs(a)
	if err != nil || !strings.HasPrefix(filesURL, "https://") {
		return false, 0, "configuration"
	}
	token, _, err := s.GetAccessToken(ctx, a)
	if err != nil || token == "" {
		return false, 0, "configuration"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, filesURL, nil)
	if err != nil {
		return false, 0, "configuration"
	}
	req.Header.Set("X-Sub2API-Video-Backend", "codex")
	if err := s.applyOpenAIAPIKeyVideoFileHeaders(ctx, req, a, token, ""); err != nil {
		return false, 0, "configuration"
	}
	proxy, err := s.codexProbeProxy(ctx, a)
	if err != nil {
		return false, 0, "network"
	}
	resp, err := s.doOpenAIVideoDirectHTTP(req, proxy, a, false)
	if err != nil {
		return false, 0, "network"
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		return false, resp.StatusCode, "network"
	}
	e := gjson.GetBytes(body, "error")
	message := e.Get("message").String()
	switch resp.StatusCode {
	case http.StatusBadRequest:
		if e.Get("code").String() == "invalid_multipart" && message == "Request must be multipart/form-data with file and purpose fields" {
			return true, resp.StatusCode, ""
		}
	case http.StatusNotFound:
		if message == "Files API is not enabled" || strings.TrimSpace(string(body)) == "404 page not found" {
			return false, resp.StatusCode, ""
		}
	case http.StatusMethodNotAllowed:
		return false, resp.StatusCode, ""
	}
	return false, resp.StatusCode, "unexpected"
}
