package qqbot

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const searchSample = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"公告确认于五月下架","annotations":[{"type":"url_citation","title":"公告","url":"https://example.org/news"}]}]}],"usage":{"input_tokens":3,"output_tokens":4}}`

func TestNativeWebSearch(t *testing.T) {
	for _, mode := range []string{"default", "override", "error", "timeout", "empty"} {
		t.Run(mode, func(t *testing.T) {
			c := DefaultConfig()
			c.ChatModel = "chat"
			c.APIKey = "test"
			want := "chat"
			if mode == "override" {
				c.WebSearchModel = "custom"
				want = "custom"
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "POST", r.Method)
				assert.Equal(t, "/v1/responses", r.URL.Path)
				assert.Equal(t, "Bearer test", r.Header.Get("Authorization"))
				var req struct {
					Model, Input string
					Tools        []map[string]string
				}
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				assert.Equal(t, want, req.Model)
				assert.Contains(t, req.Input, "下架时间")
				assert.Equal(t, []map[string]string{{"type": "web_search"}}, req.Tools)
				switch mode {
				case "error":
					w.WriteHeader(400)
				case "timeout":
					<-r.Context().Done()
				case "empty":
					ioWrite := []byte(`{"output":[]}`)
					_, _ = w.Write(ioWrite)
				default:
					_, _ = w.Write([]byte(searchSample))
				}
			}))
			defer srv.Close()
			c.BaseURL = srv.URL + "/v1"
			s := &Service{http: srv.Client()}
			turn := chatTurnResult{SearchQuery: "下架时间"}
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			got := s.nativeWebSearch(ctx, c, &turn)
			if mode == "default" || mode == "override" {
				require.Contains(t, got, "五月下架")
				require.Contains(t, got, "公告 https://example.org/news")
				require.EqualValues(t, 3, turn.InputTokens)
			} else {
				require.Equal(t, noSearchResult, got)
			}
		})
	}
}
func TestWebSearchArguments(t *testing.T) {
	for _, args := range []string{`{}`, `{"query":"  "}`, `{"query":1}`, `{"query":"x","extra":true}`, `{"query":"x"}{}`, `{"query":"` + strings.Repeat("字", 201) + `"}`} {
		_, err := validateWebSearch(chatTurnResult{}, args)
		require.Error(t, err)
	}
	var c Config
	require.NoError(t, json.Unmarshal([]byte(`{}`), &c))
	require.False(t, c.WebSearchEnabled)
	require.Equal(t, 100, c.WebSearchDailyLimit)
	require.NoError(t, json.Unmarshal([]byte(`{"web_search_daily_limit":0}`), &c))
	require.Zero(t, c.WebSearchDailyLimit)
}
