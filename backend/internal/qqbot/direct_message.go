package qqbot

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

const directMessageCreate = "C2C_MESSAGE_CREATE"

var directOpenID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,124}$`)

// Private peers must be explicitly allowed as c2c:<user_openid>. Namespace
// both identities so neither group history nor group privileges can bleed in.
func prepareDirectMessage(c Config, p *Payload, e *Event) bool {
	var envelope struct {
		Author struct {
			OpenID string `json:"user_openid"`
		} `json:"author"`
	}
	if json.Unmarshal(p.Data, &envelope) != nil || !directOpenID.MatchString(envelope.Author.OpenID) || e.Author.Bot || !c.Enabled {
		return false
	}
	peer := "c2c:" + envelope.Author.OpenID
	if !c.allows(peer) || e.GroupID != "" || e.ID == "" || len(e.ID) > 1024 {
		return false
	}
	e.GroupID, e.Author.MemberID, e.Author.MemberRole = peer, peer, ""
	p.Data, _ = json.Marshal(e)
	return true
}

// Reuse bounded passive delivery and usage accounting, without enabling group
// tools, membership actions or commands for a private correspondent.
func (s *Service) directMessage(ctx context.Context, c Config, j *Job, e Event) error {
	j.Kind = "chat"
	if privateCommandText(e.Content, c.CustomCommands...) {
		return s.send(ctx, c, *j, "私聊只支持聊天和看图，请勿发送账号凭据。", nil, 1)
	}
	if j.ResultText != "" {
		return s.send(ctx, c, *j, j.ResultText, nil, 1)
	}
	if err := s.reserveUsage(ctx, c, *j, "chat"); err != nil {
		return s.send(ctx, c, *j, "服务暂时不可用，请稍后重试。", nil, 1)
	}
	prompt := strings.TrimSpace(e.Content)
	if prompt == "" {
		prompt = "请分析这条消息的内容。"
	}
	input, err := s.chatMessage(ctx, c, e, limitText(prompt, 6000), nil)
	if err != nil {
		return s.send(ctx, c, *j, "图片无效，请检查后重新发送。", nil, 1)
	}
	messages := s.historyForQuestion(ctx, c, *j, prompt)
	messages = appendCurrentMessage(messages, groupUserMessage(c, e, input))
	j.ResultText, j.InputTokens, j.OutputTokens, err = s.chatReply(ctx, c, messages)
	if err != nil {
		j.Error = "私聊回复生成失败"
		return err
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE qq_bot_jobs SET result_text=$2,input_tokens=$3,output_tokens=$4 WHERE id=$1`, j.ID, j.ResultText, j.InputTokens, j.OutputTokens); err != nil {
		return err
	}
	j.ShareHistory = shareableGroupEvent(e, nil, c.CustomCommands...)
	return s.send(ctx, c, *j, j.ResultText, nil, 1)
}
