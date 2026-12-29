package qqbot

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

// Only the last user message can trigger a search. Preview messages use the
// group envelope, whose nickname and identifiers must stay out of queries.
func (s *Service) siteChatTurn(ctx context.Context, c Config, messages []Message) (chatTurnResult, error) {
	var question string
	if n := len(messages); n > 0 && messages[n-1].Role == "user" {
		question = messages[n-1].Content
		var entry groupHistoryEntry
		if json.Unmarshal([]byte(question), &entry) == nil && entry.Speaker != "" {
			question = entry.Text
		}
	}
	return s.siteChatQuestion(ctx, c, messages, question)
}

// Live jobs supply the original prompt before quoted text and image notes
// are attached. Search is outside the retry loop so retries cannot reserve twice.
func (s *Service) siteChatQuestion(ctx context.Context, c Config, messages []Message, question string) (chatTurnResult, error) {
	question = strings.TrimSpace(question)
	eligible := c.WebSearchEnabled && question != "" && !siteSearchExcluded(question)
	if eligible && timelyQuestion(question) {
		return s.forceSearch(ctx, c, messages, question, chatTurnResult{ChatExecution: ChatExecution{UsageComplete: true}})
	}
	turn, err := retryChatTurn(ctx, func(attemptCtx context.Context) (chatTurnResult, error) {
		return s.siteChatTurnOnce(attemptCtx, c, messages)
	}, siteChatPolicy(ctx))
	if err != nil || turn.SiteQuery != nil {
		return turn, err
	}
	if turn.SearchQuery != "" {
		return s.answerWebSearch(ctx, c, messages, turn, false)
	}
	if eligible && turn.ImagePlan == nil && turn.ImagePrompt == "" && unverifiedClaim(turn.Text) {
		return s.forceSearch(ctx, c, messages, question, turn)
	}
	return turn, nil
}

func (s *Service) forceSearch(ctx context.Context, c Config, messages []Message, question string, turn chatTurnResult) (chatTurnResult, error) {
	query := []rune(question)
	turn.SearchQuery = string(query[:min(len(query), 200)])
	return s.answerWebSearch(ctx, c, messages, turn, true)
}

func matchesSearchPhrase(text string, phrases ...string) bool {
	for _, phrase := range phrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

func siteSearchExcluded(text string) bool {
	return matchesSearchPhrase(text, "本站", "价格", "报价", "倍率", "余额", "充值", "分组", "签到", "绑定", "用量", "订单", "账户", "账号", "渠道", "群规", "抽奖", "兑换码", "密钥", "密码", "验证码", "令牌", "邮箱", "sk-", "@")
}

// ASCII boundaries allow Chinese adjacent to SEC without matching seconds.
var filingMarker = regexp.MustCompile(`(?i)\b(SEC|8-K)\b`)

func timelyQuestion(text string) bool {
	return filingMarker.MatchString(text) || matchesSearchPhrase(text, "新闻", "最新消息", "发布了", "已发布", "刚发布", "下架", "上架时间", "官方宣布", "官方公告", "公告称", "股价", "收购", "被盗", "泄露", "真的吗", "是真的吗", "求证")
}

// Match explicit claims of failed lookup or verification. Generic uncertainty
// (e.g. 不知道) alone does not justify spending the shared search quota.
func unverifiedClaim(text string) bool {
	return matchesSearchPhrase(text, "没查到", "没有查到", "查不到", "未查到", "无法核实", "没法核实", "未能核实", "没有找到", "没找到", "未找到", "没搜到", "搜不到")
}
