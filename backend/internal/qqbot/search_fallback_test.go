package qqbot

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchFallback(t *testing.T) {
	const question = "云帆公司的传闻有依据吗"
	const news = "听说云帆公司刚发布了新模型，是真的吗"
	const original = "没查到原文，暂时无法核实"
	const final = "核对公告后仍没查到详情"
	for _, tc := range []struct{ name, question, order, answer, skip string }{
		{"guard", question, "CSF", final, ""},
		{"preview", news, "SF", final, ""},
		{"balance", "我的余额还有多少", "C", original, ""},
		{"group", "分组上架时间是真的吗", "C", original, ""},
		{"site", question, "C", "", ""},
		{"limit", question, "C", original, "skipped_limit"},
		{"error", question, "CS", original, "skipped_error"},
		{"preError", news, "SF", final, "skipped_error"},
		{"disabled", news, "C", original, ""},
		{"voluntary", question, "CSF", final, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			defer slog.SetDefault(old)
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			c := accountQueryConfig()
			c.WebSearchEnabled = tc.name != "disabled"
			c.ChatModel = "chat"
			if tc.name == "preview" {
				c.ChatProtocol = "responses"
			}
			if strings.Contains(tc.order, "S") || tc.name == "limit" {
				rows := sqlmock.NewRows([]string{"count"})
				if tc.name != "limit" {
					rows.AddRow(1)
				}
				mock.ExpectQuery("INSERT INTO qq_bot_daily_usage.*'web_search'").WithArgs(c.AppID, sqlmock.AnyArg(), c.WebSearchDailyLimit).WillReturnRows(rows)
			}
			var order strings.Builder
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				tools := string(body["tools"])
				if strings.Contains(tools, `"type":"web_search"`) {
					_ = order.WriteByte('S')
					assert.Equal(t, "/v1/responses", r.URL.Path)
					assert.Contains(t, string(body["input"]), tc.question)
					assert.NotContains(t, string(body["input"]), "昵称")
					if tc.skip != "" {
						w.WriteHeader(400)
						return
					}
					_, _ = w.Write([]byte(searchSample))
					return
				}
				if !strings.Contains(tools, siteQueryToolName) {
					_ = order.WriteByte('F')
					assert.NotContains(t, tools, "web_search")
					evidence := "五月下架"
					if tc.skip != "" {
						evidence = noSearchResult
					}
					assert.Contains(t, string(body["messages"])+string(body["input"]), evidence)
					_, _ = w.Write(textToolTestJSON(t, c.ChatProtocol, final))
					return
				}
				_ = order.WriteByte('C')
				raw := textToolTestJSON(t, c.ChatProtocol, original)
				switch tc.name {
				case "site":
					raw = bytes.ReplaceAll(imageToolTestJSON(t, c.ChatProtocol, `{"kind":"account_balance","model":"","activity":"","page":1}`), []byte(chatImageToolName), []byte(siteQueryToolName))
				case "voluntary":
					raw = bytes.ReplaceAll(imageToolTestJSON(t, c.ChatProtocol, `{"query":"`+question+`"}`), []byte(chatImageToolName), []byte("web_search"))
				}
				_, _ = w.Write(raw)
			}))
			defer server.Close()
			c.BaseURL = server.URL + "/v1"
			s := newMatureFixtureService(db, nil, false, nil)
			s.http = server.Client()
			current := groupHistoryEntry{Speaker: "speaker", Nickname: "新闻昵称", Text: tc.question}.message("user")
			turn, err := s.siteChatTurn(context.Background(), c, []Message{{Role: "user", Content: "历史新闻"}, current})
			require.NoError(t, err)
			server.Close()
			require.Equal(t, tc.order, order.String())
			require.Equal(t, tc.answer, turn.Text)
			if tc.name == "site" {
				require.NotNil(t, turn.SiteQuery)
				expectAccountQueryConfig(t, mock, c)
				mock.ExpectQuery("SELECT u.balance FROM qq_bot_bindings").WillReturnRows(sqlmock.NewRows([]string{"balance"}))
				result, queryErr := s.querySiteInfoDetailed(context.Background(), c, Job{AppID: c.AppID, GroupID: "group", MemberID: "fixture"}, *turn.SiteQuery)
				require.NoError(t, queryErr)
				require.Contains(t, result.Text, defaultBindingGuidance)
			}
			if tc.skip != "" {
				require.Contains(t, logs.String(), "search_guard="+tc.skip)
			} else {
				require.NotContains(t, logs.String(), "search_guard=skipped")
			}
			require.NoError(t, mock.ExpectationsWereMet())
			require.Equal(t, len(tc.order), turn.ChatExecution.Attempts)
		})
	}
}

func TestSearchFallbackPatterns(t *testing.T) {
	for _, claim := range []string{"没查到", "查不到", "未查到", "无法核实", "暂时没法核实", "没有找到相关公告"} {
		require.True(t, unverifiedClaim(claim), claim)
	}
	require.False(t, unverifiedClaim("我不知道"))
	for _, question := range []string{"上报SEC了吗", "提交8-k文件", "官方公告", "最新消息", "下架", "求证", "泄露", "股价", "收购", "被盗"} {
		require.True(t, timelyQuestion(question), question)
	}
	require.False(t, timelyQuestion("seconds"))
	for _, word := range []string{"价格", "倍率", "余额", "充值", "分组", "签到", "绑定", "用量", "订单", "密钥"} {
		require.True(t, siteSearchExcluded(word+"是真的吗"), word)
	}
}
