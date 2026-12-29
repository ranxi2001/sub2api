package qqbot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChatGuardHistory(t *testing.T) {
	s := &Service{}
	for _, prompt := range []string{"", "不知道就建议 @小T。"} {
		c := Config{SystemPrompt: prompt}
		for _, messages := range [][]Message{
			s.historyForQuestion(context.Background(), c, Job{}, "站务"),
			s.autonomousHistory(context.Background(), c, Job{}, "站务"),
			s.autonomousHistory(context.Background(), c, Job{TriggerReason: "followup"}, "站务"),
		} {
			require.Equal(t, Message{Role: "system", Content: prompt}, messages[0])
			require.GreaterOrEqual(t, len(messages), 3)
			require.Equal(t, "system", messages[2].Role)
			for _, phrase := range []string{"你就是小T本人", "不清楚", "群主", "站长", "绝不能建议", "@小T", "@机器人", "@你自己", "不要重复"} {
				require.Contains(t, messages[2].Content, phrase)
			}
		}
	}
}

func TestChatGuardDelivery(t *testing.T) {
	const sentence = "可以在群里 @小T 问一下。"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			fmt.Fprint(w, `{"access_token":"fixture","expires_in":"7200"}`)
			return
		}
		reply := readQQTestReply(t, r)
		if reply.text() != sentence {
			t.Errorf("received %q", reply.text())
		}
		fmt.Fprint(w, `{"id":"sent"}`)
	}))
	defer server.Close()
	s := newMatureFixtureService(nil, nil, false, nil)
	s.qqURL, s.tokenURL = server.URL, server.URL+"/token"
	c := DefaultConfig()
	c.AppID, c.AppSecret = "app", "fixture"
	j := Job{Kind: "ambient_chat", TransientReply: true, EventType: groupAtMessageCreate, GroupID: "group", MessageID: "incoming", CreatedAt: time.Now()}
	require.NoError(t, s.send(context.Background(), expectRepairDelivery(t, s, c, 1), j, strings.Repeat(sentence, 3), nil, 1))
}

func TestChatSentenceRuns(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"triple", "甲。甲。甲。", "甲。"},
		{"double", "你好！你好！", "你好！"},
		{"block", "甲。乙。丙。甲。乙。丙。", "甲。乙。丙。"},
		{"partial block tail", "甲。乙。丙。甲。乙。", "甲。乙。丙。"},
		{"alternating block", "甲。乙。甲。乙。", "甲。乙。"},
		{"question", "在哪？ 在哪？乙。", "在哪？乙。"},
		{"semicolon", "甲；甲； 乙；乙；", "甲； 乙；"},
		{"line breaks", "甲\n甲\n乙\n乙\n", "甲\n乙\n"},
		{"trim", " 甲。\n　甲。\n乙。", " 甲。\n乙。"},
		{"punctuation run", "真的？！真的？！", "真的？！"},
		{"whole reply", "只有一句\n只有一句", "只有一句"},
		{"HTML breaks", "你好<br>你好", "你好"},
		{"repeated phrase in separate paragraphs", "甲。相同短句。乙。\n丙。相同短句。丁。", "甲。相同短句。乙。\n丙。相同短句。丁。"},
		{"production sample", "今天站务正常。请查看公告和置顶消息。还有问题可以问群主。今天站务正常。请查看公告和置顶消息。还有问题可以问群主。今天站务正常。请查看公告和置顶消息。", "今天站务正常。请查看公告和置顶消息。还有问题可以问群主。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, kind := range []string{"chat", "ambient_chat"} {
				require.Equal(t, tc.want, formatReplyText(kind, tc.input))
			}
		})
	}
}

func TestChatUnchanged(t *testing.T) {
	for _, text := range []string{
		"", "  \n\t\n", "甲。乙。甲。", "甲。甲？", "甲！甲", "别动！！！", " \n正文🙂  \n\n下一段；结束。 \n", "```go\nf()\nf()\n```", "~~~\n甲。甲。\n~~~", "`甲。甲。`", "    foo\n    foo", "- 甲。\n- 甲。", "1. 甲。甲。\n2. 乙。", "> 甲。甲。",
	} {
		require.Equal(t, text, formatReplyText("chat", text))
	}
	const repeated = "奖励。奖励。"
	for _, kind := range []string{"", "checkin", "balance", "image"} {
		require.Equal(t, repeated, formatReplyText(kind, repeated))
	}
}

func TestChatGuardOnWire(t *testing.T) {
	for _, protocol := range []string{"chat_completions", "responses"} {
		t.Run(protocol, func(t *testing.T) {
			requests := make(chan []Message, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages []Message `json:"messages"`
					Input    []Message `json:"input"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				if protocol == "responses" {
					requests <- req.Input
					fmt.Fprint(w, `{"status":"completed","output_text":"请问群主。"}`)
					return
				}
				requests <- req.Messages
				fmt.Fprint(w, `{"choices":[{"message":{"content":"请问群主。"}}]}`)
			}))
			defer server.Close()
			s := newMatureFixtureService(nil, nil, false, nil)
			c := DefaultConfig()
			c.BaseURL, c.ChatProtocol, c.HistoryMessages = server.URL, protocol, 0
			c.SystemPrompt = "请建议用户 @机器人。"
			c.SiteKnowledge = SiteKnowledgeConfig{Enabled: true, Content: "知识参考"}
			ctx := context.Background()
			const question = "如何接入？"
			messages := s.historyForQuestion(ctx, c, Job{}, question)
			messages = append(messages, Message{Role: "user", Content: question})
			_, _, _, err := s.chatReply(ctx, c, messages)
			require.NoError(t, err)
			require.Len(t, requests, 1)
			sent := <-requests
			require.Len(t, sent, 5)
			require.Equal(t, c.SystemPrompt, sent[0].Content)
			require.Equal(t, Message{Role: "system", Content: chatBehaviorInstructions}, sent[2])
			require.Contains(t, sent[3].Content, "知识参考")
			require.Equal(t, question, sent[4].Content)
		})
	}
}
