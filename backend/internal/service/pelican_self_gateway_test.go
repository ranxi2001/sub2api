package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPelicanSelfClosedUntilEnabled(t *testing.T) {
	ctx := context.Background()
	repo := &showcaseRuntimeSettingRepo{values: map[string]string{SettingKeyPelicanShowcaseEnabled: "true"}}
	settings := &SettingService{settingRepo: repo}
	s := ProvidePelicanShowcaseService(nil, settings, nil, nil, nil, nil).SelfTests
	cfg, err := s.Settings(ctx)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	_, err = s.Options(ctx, 10)
	require.ErrorIs(t, err, ErrPelicanSelfClosed)
	cfg.Enabled = true
	require.False(t, cfg.valid())
	cfg.GroupIDs = []int64{1}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	repo.values[SettingKeyPelicanSelfTests] = string(raw)
	runtime, err := s.runtime(ctx, false)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(-7*24*time.Hour), runtime.Since, time.Second)
	repo.values[SettingKeyPelicanShowcaseConfig] = `{"auto_cleanup":true,"retention_days":13,"max_items":1}`
	runtime, err = s.runtime(ctx, false)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(-13*24*time.Hour), runtime.Since, time.Second)
	repo.values[SettingKeyPelicanShowcaseConfig] = `{"auto_cleanup":false,"retention_days":13}`
	runtime, err = s.runtime(ctx, false)
	require.NoError(t, err)
	require.True(t, runtime.Since.IsZero())
	repo.values[SettingKeyPelicanShowcaseEnabled] = "false"
	_, err = s.Options(ctx, 10)
	require.ErrorIs(t, err, ErrPelicanSelfClosed)
	repo.values[SettingKeyPelicanSelfTests] = "broken"
	_, err = s.Settings(ctx)
	require.Error(t, err)
	_, err = s.Start(ctx, 10, PelicanSelfInput{}, nil, "")
	require.ErrorIs(t, err, errPelicanParameters)
}

func TestPelicanSelfTargetMustMatchOwnerKeyAndGroup(t *testing.T) {
	gid := int64(4)
	key := &APIKey{ID: 3, Key: pelicanLocator(1, 4), UserID: 1, Status: StatusActive, GroupID: &gid}
	ctx := context.Background()
	_, ok := PelicanSelfTarget(ctx, key)
	require.False(t, ok)
	ctx = context.WithValue(ctx, pelicanTargetKey{}, pelicanTarget{1, 3, 4})
	id, ok := PelicanSelfTarget(ctx, key)
	require.True(t, ok)
	require.EqualValues(t, 4, id)
	for _, change := range []func(*APIKey){
		func(k *APIKey) { k.Key = "personal" }, func(k *APIKey) { k.ID++ }, func(k *APIKey) { k.UserID++ }, func(k *APIKey) { k.GroupIDs = []int64{2} },
		func(k *APIKey) { k.TeamID = &k.ID }, func(k *APIKey) { k.Status = StatusAPIKeyDisabled },
		func(k *APIKey) { k.Quota, k.QuotaUsed = 1, 1 }, func(k *APIKey) { now := time.Now().Add(-time.Second); k.ExpiresAt = &now },
	} {
		other := *key
		change(&other)
		id, ok = PelicanSelfTarget(ctx, &other)
		require.True(t, ok)
		require.Zero(t, id)
	}
}

type pelicanSampleSink struct {
	PelicanSelfTestRepository
	body, code    string
	cleanedBefore []time.Time
}

func (r *pelicanSampleSink) Cleanup(_ context.Context, before time.Time) error {
	r.cleanedBefore = append(r.cleanedBefore, before)
	return nil
}

func (r *pelicanSampleSink) Finish(_ context.Context, _ int64, body, code string, _ int64) error {
	r.body, r.code = body, code
	return nil
}

func TestPelicanSelfGatewayRequest(t *testing.T) {
	for _, tc := range []struct {
		path          string
		model         string
		max           int
		field, events string
	}{
		{"/v1/responses", "gpt-6.3-astra", 0, "input.0.content.0.text", `data: {"type":"response.output_text.delta","delta":"<svg />"}
data: {"type":"response.completed","response":{"status":"completed"}}`},
		{"/v1/messages", "claude-opus-4-6", pelicanClaudeMaxTokens, "messages.0.content", `data: {"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hidden"}}
data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"<svg />"}}
data: {"type":"message_stop"}`},
	} {
		sink := &pelicanSampleSink{}
		s := &PelicanSelfTestService{repo: sink}
		key := &APIKey{ID: 9, UserID: 8, Key: "test-only", GroupIDs: []int64{2}, Status: StatusActive}
		target := &PelicanSelfBatch{UserID: 8, KeyID: 9, PelicanSelfInput: PelicanSelfInput{GroupID: 2, ModelID: tc.model, Effort: "high"},
			Question: &PelicanTestConfig{ActualPrompt: "server snapshot"}, MaxTokens: tc.max}
		router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, tc.path, r.URL.Path)
			require.Equal(t, "Bearer test-only", r.Header.Get("Authorization"))
			require.Equal(t, "192.0.2.1:0", r.RemoteAddr)
			require.Equal(t, "unique", r.Context().Value(ctxkey.ClientRequestID))
			data, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.Equal(t, "server snapshot", gjson.GetBytes(data, tc.field).String())
			require.EqualValues(t, tc.max, gjson.GetBytes(data, "max_tokens").Int())
			require.True(t, gjson.GetBytes(data, "stream").Bool())
			_, _ = io.WriteString(w, tc.events)
		})
		s.run(router, "192.0.2.1", key, target, PelicanSelfSample{ID: 5, RequestID: "unique"})
		require.Empty(t, sink.code)
		require.Equal(t, "<svg />", sink.body)
	}
}

func TestPelicanSelfLongStream(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := &pelicanSelfStream{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	metadata := `data: {"type":"response.reasoning.delta","delta":"` + strings.Repeat("x", 4096) + "\"}\r\n\r\n"
	for range 1536 {
		_, err := io.WriteString(w, metadata)
		require.NoError(t, err)
	}
	raw := `data: {"type":"response.output_text.delta","delta":"<svg>鹈鹕</svg>"}` +
		"\r\n\r\n" + `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"duplicate"}]}]}}`
	for _, b := range []byte(raw) {
		_, err := w.Write([]byte{b})
		require.NoError(t, err)
	}
	body, code := w.result()
	require.NoError(t, ctx.Err())
	require.Empty(t, code)
	require.Equal(t, "<svg>鹈鹕</svg>", body)
	require.Zero(t, w.Body.Len())

	// A large transport is fine, a large work is not.
	w = &pelicanSelfStream{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	_, err := w.WriteString(`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"` + strings.Repeat("x", (2<<20)+1) + "\"}}\n")
	require.ErrorIs(t, err, io.ErrShortWrite)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	body, code = w.result()
	require.Empty(t, body)
	require.Equal(t, "too_large", code)

	w = &pelicanSelfStream{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	_, err = w.Write(make([]byte, (16<<20)+1))
	require.ErrorIs(t, err, io.ErrShortWrite)
	require.Empty(t, w.line)
	require.Equal(t, "event_too_large", w.failure)
}

func TestPelicanSelfRejectsPartialAndNonArtwork(t *testing.T) {
	pelicanSelfOutput := func(raw string) (string, string) {
		w := &pelicanSelfStream{ResponseRecorder: httptest.NewRecorder(), cancel: func() {}}
		_, err := w.WriteString(raw)
		require.NoError(t, err)
		return w.result()
	}
	partial := `data: {"type":"response.output_text.delta","delta":"<svg>"}` + "\n"
	for _, raw := range []string{
		partial, partial + `data: {"type":"response.incomplete"}` + "\n",
		partial + `data: {"type":"response.completed","response":{"status":"failed"}}`,
		`data: {"type":"response.completed"}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`,
	} {
		body, code := pelicanSelfOutput(raw)
		require.Empty(t, body)
		require.NotEmpty(t, code)
	}
	body, code := pelicanSelfOutput(`data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"<html></html>"}]}]}}`)
	require.Empty(t, code)
	require.Equal(t, "<html></html>", body)
	require.Equal(t, 48, len([]rune(pelicanQuestionName(&PelicanTestConfig{PelicanQuestion: &PelicanQuestion{Prompt: strings.Repeat("题", 60)}}))))
}

func TestPelicanManagedKeyCannotAuthenticateByLocator(t *testing.T) {
	keys := &APIKeyService{}
	plain := context.Background()
	owned := context.WithValue(plain, pelicanTargetKey{}, pelicanTarget{user: 1, key: 2, group: 3})
	for _, get := range []func(context.Context, string) (*APIKey, error){keys.GetByKey, keys.GetByKeyUncached} {
		for _, test := range []struct {
			ctx   context.Context
			value string
		}{
			{plain, pelicanLocator(1, 3)}, {owned, pelicanLocator(9, 3)}, {owned, pelicanLocator(1, 4)}, {owned, "app:other"},
		} {
			key, err := get(test.ctx, test.value)
			require.ErrorIs(t, err, ErrAPIKeyNotFound)
			require.Nil(t, key)
		}
	}
}

func TestPelicanPersonalPrompt(t *testing.T) {
	s := &PelicanSelfTestService{}
	for _, p := range []string{"  ", CandyPrompt, strings.Repeat("x", 32001), "a\x00b"} {
		_, err := s.personalQuestion(context.Background(), 1, &p)
		require.Error(t, err)
	}
	p := "  pelican with a blue kite  "
	q, err := s.personalQuestion(context.Background(), 1, &p)
	require.NoError(t, err)
	require.Equal(t, "pelican with a blue kite", pelicanQuestionName(q))
	require.Contains(t, q.ActualPrompt, PelicanDeliveryContract)
	require.Equal(t, "personal", q.PelicanQuestion.Source)
}
