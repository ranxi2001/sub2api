package qqbot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Decode the wire payload and reject combinations QQ does not render as intended.
type qqTestReply struct {
	MsgType   int               `json:"msg_type"`
	Content   string            `json:"content"`
	MsgID     string            `json:"msg_id"`
	Reference map[string]string `json:"message_reference"`
	EventID   string            `json:"event_id"`
	Sequence  int               `json:"msg_seq"`
	Keyboard  *messageKeyboard  `json:"keyboard"`
	Markdown  *struct {
		Content string `json:"content"`
	} `json:"markdown"`
	Media *struct {
		FileInfo string `json:"file_info"`
	} `json:"media"`
}

func readQQTestReply(t *testing.T, r *http.Request) qqTestReply {
	t.Helper()
	var raw map[string]json.RawMessage
	require.NoError(t, json.NewDecoder(r.Body).Decode(&raw))
	data, err := json.Marshal(raw)
	require.NoError(t, err)
	var reply qqTestReply
	require.NoError(t, json.Unmarshal(data, &reply))
	if reply.EventID != "" {
		require.NotContains(t, raw, "msg_id")
	}
	require.Contains(t, raw, "msg_type")
	switch reply.MsgType {
	case 0:
		require.Contains(t, raw, "content")
		require.NotContains(t, raw, "markdown")
		require.NotContains(t, raw, "media")
		require.NotContains(t, raw, "keyboard")
	case 2:
		require.NotContains(t, raw, "content")
		require.NotContains(t, raw, "ark")
		require.NotContains(t, raw, "media")
		require.NotNil(t, reply.Markdown)
		require.NotEmpty(t, reply.Markdown.Content)
	case 7:
		require.NotContains(t, raw, "content")
		require.NotContains(t, raw, "markdown")
		require.NotNil(t, reply.Media)
		require.NotEmpty(t, reply.Media.FileInfo)
	default:
		t.Errorf("unexpected QQ message type: %d", reply.MsgType)
	}
	return reply
}

func (r qqTestReply) text() string {
	if r.Markdown != nil {
		return r.Markdown.Content
	}
	return r.Content
}

func requirePlainReply(t *testing.T, reply *qqTestReply, id, idx, text string) {
	t.Helper()
	require.NotNil(t, reply)
	require.Equal(t, 0, reply.MsgType)
	require.Equal(t, id, reply.MsgID)
	require.Equal(t, idx, reply.Reference["message_id"])
	require.NotContains(t, reply.Content, "qqbot-at-user")
	require.Equal(t, text, reply.Content)
}

func TestChatReplyWireFormat(t *testing.T) {
	const mention = "<qqbot-at-user id=\"member\" />\n"
	for _, tc := range []struct {
		name, kind, event, input string
		keyboard                 *messageKeyboard
		wantType                 int
		wantText                 string
		wantMention              bool
	}{
		{name: "chat chunk", input: ` <qqbot-at-user id="other" /> 正<qqbot-at-user/>文 `, kind: "chat", event: groupMessageCreate, wantType: 0, wantText: "正文"},
		{name: "ambient chunk", input: "正文\n\n <qqbot-at-user>\n\n1 < 2", kind: "ambient_chat", event: groupMessageCreate, wantType: 0, wantText: "正文\n\n1 < 2"},
		{name: "keyboard", input: mention + "正文", kind: "chat", event: interactionCreate, keyboard: &messageKeyboard{}, wantType: 2, wantText: mention + "正文", wantMention: true},
		{name: "command", input: `正<qqbot-at-user id="bad"/>文`, kind: "help", event: groupMessageCreate, wantType: 2, wantText: mention + "正文", wantMention: true},
		{name: "code example", input: "```html\n<p><qqbot-at-user /></p>\n```", kind: "help", event: groupMessageCreate, wantType: 2, wantText: mention + "```html\n<p></p>\n```", wantMention: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := make(chan qqTestReply, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/token":
					_, _ = w.Write([]byte(`{"access_token":"qq-token","expires_in":"7200"}`))
				case "/v2/groups/group/messages":
					replies <- readQQTestReply(t, r)
					_, _ = w.Write([]byte(`{"id":"sent"}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			s := newMatureFixtureService(nil, nil, false, nil)
			s.qqURL, s.tokenURL = server.URL, server.URL+"/token"
			c := DefaultConfig()
			c.AppID, c.AppSecret = "app", "qq-secret"
			j := Job{
				TransientReply: true, Kind: tc.kind, EventType: tc.event, CreatedAt: time.Now(),
				GroupID: "group", MemberID: "member", MessageID: "incoming", ReplyReference: "quoted",
			}
			c = expectRepairDelivery(t, s, c, 1)
			require.NoError(t, s.sendFormattedWithKeyboard(context.Background(), c, j, tc.input, nil, 3, tc.keyboard))
			reply := <-replies
			require.Equal(t, tc.wantType, reply.MsgType)
			require.Equal(t, tc.wantText, reply.text())
			if tc.wantType == 0 {
				require.NotContains(t, reply.Content, "qqbot-at-user")
				require.True(t, strings.HasPrefix(reply.Content, "正文"))
			} else if tc.wantMention {
				require.Contains(t, reply.Markdown.Content, "qqbot-at-user")
			}
			require.Equal(t, tc.keyboard, reply.Keyboard)
			require.Equal(t, 3, reply.Sequence)
			require.Equal(t, "quoted", reply.Reference["message_id"])
			if tc.event == interactionCreate {
				require.Equal(t, "incoming", reply.EventID)
			} else {
				require.Equal(t, "incoming", reply.MsgID)
			}
			if tc.wantType == 0 {
				c = expectRepairDelivery(t, s, c, 1)
				require.NoError(t, s.send(context.Background(), c, j, strings.Repeat("中", 1801), nil, 1))
				fallback := <-replies
				require.Equal(t, 0, fallback.MsgType)
				require.Len(t, []rune(fallback.Content), 1800)
				require.True(t, strings.HasSuffix(fallback.Content, "…"))
			}
		})
	}
}

func TestSplitReplyRemovesMentionsBeforeChunking(t *testing.T) {
	start := strings.Repeat("中", 1499)
	require.Equal(t, []string{start + "文"}, splitReply(start+`<qqbot-at-user id="other" />文`, 1))
	require.Equal(t, []string{"暂无内容。"}, splitReply(" <qqbot-at-user /> ", 1))
}
