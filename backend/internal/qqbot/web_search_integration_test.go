//go:build integration

package qqbot

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWebSearchJob(t *testing.T) {
	for _, mode := range []string{"success", "failure", "disabled", "limit", "responses"} {
		t.Run(mode, func(t *testing.T) {
			db := testDB(t)
			s := savedBot(t, db)
			ctx := context.Background()
			c, err := s.Config(ctx)
			require.NoError(t, err)
			c.WebSearchEnabled = mode != "disabled"
			c.WebSearchDailyLimit = 1
			if mode == "responses" {
				c.ChatProtocol = "responses"
				c.WebSearchDailyLimit = 0
			}
			if mode == "limit" {
				_, err = db.Exec(`INSERT INTO qq_bot_daily_usage VALUES('app','all',$1,'web_search',1)`, day(time.Now()))
				require.NoError(t, err)
			}
			var searches, chats atomic.Int32
			const answer = "五月下架，来源：公告 https://example.org/news"
			const fallback = "不清楚，请问群主。"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/token":
					w.Write([]byte(`{"access_token":"test-token","expires_in":7200}`))
				case "/v2/groups/group/messages":
					w.Write([]byte(`{"id":"sent"}`))
				case "/v1/chat/completions", "/v1/responses":
					var request map[string]json.RawMessage
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&request))
					tools := string(request["tools"])
					if strings.Contains(tools, `"type":"web_search"`) {
						searches.Add(1)
						assert.Equal(t, "/v1/responses", r.URL.Path)
						if mode == "failure" {
							w.WriteHeader(400)
							return
						}
						w.Write([]byte(searchSample))
						return
					}
					content := string(request["messages"]) + string(request["input"])
					if chats.Add(1) == 1 {
						if mode == "disabled" {
							assert.NotContains(t, tools+content, "web_search")
							w.Write(textToolTestJSON(t, c.ChatProtocol, fallback))
							return
						}
						assert.Contains(t, tools, "web_search")
						w.Write([]byte(strings.ReplaceAll(string(imageToolTestJSON(t, c.ChatProtocol, `{"query":"下架时间"}`)), "generate_image", "web_search")))
						return
					}
					assert.NotContains(t, tools, "web_search")
					assert.NotContains(t, tools, "query_site_info")
					assert.Contains(t, tools, "reply_text")
					if mode == "success" || mode == "responses" {
						assert.Contains(t, content, "五月下架")
						assert.Contains(t, content, "公告 https://example.org/news")
						w.Write(textToolTestJSON(t, c.ChatProtocol, answer))
					} else {
						assert.Contains(t, content, noSearchResult)
						w.Write(textToolTestJSON(t, c.ChatProtocol, fallback))
					}
				default:
					t.Errorf("unexpected %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			c.BaseURL = server.URL + "/v1"
			_, err = s.SaveConfig(ctx, c)
			require.NoError(t, err)
			s.qqURL, s.tokenURL = server.URL, server.URL+"/token"
			enqueueSharedTestEvent(t, s, c, sharedTestEvent("current", "group", "member", "gpt-5.6-sol 什么时候下架的？"), groupAtMessageCreate)
			s.runOne(ctx)
			var status, text string
			var in, out int
			require.NoError(t, db.QueryRow(`SELECT status,result_text,input_tokens,output_tokens FROM qq_bot_jobs WHERE message_id='current'`).Scan(&status, &text, &in, &out))
			require.Equal(t, "completed", status, text)
			if mode == "disabled" || mode == "limit" {
				require.Zero(t, searches.Load())
			} else {
				require.EqualValues(t, 1, searches.Load())
			}
			if mode == "success" || mode == "responses" {
				require.Equal(t, answer, text)
				require.Equal(t, 25, in)
				require.Equal(t, 18, out)
			} else {
				require.Equal(t, fallback, text)
			}
		})
	}
}
