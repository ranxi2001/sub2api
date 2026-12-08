package service

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// clientFacingUpstreamUnavailableMessage 是替换掉上游内部文案后回显给客户的那句话。
// 与 handleErrorResponse 里 5xx 使用的兜底文案保持一致，客户端已经有对应处理。
const clientFacingUpstreamUnavailableMessage = "Upstream service temporarily unavailable"

// upstreamAddressPattern 只匹配 IP 字面量、IPv6 和 localhost 形式的 URL。
// 不能见到 "://" 就替换：上游在 400 里也可能带合法文档地址，那类消息会先经过
// sanitizeUpstreamErrorMessage 只遮敏感 query 参数，仍然是客户需要看到的。
var upstreamAddressPattern = regexp.MustCompile(`://(?:localhost|\[[0-9a-f:]+\]|[0-9]{1,3}(?:\.[0-9]{1,3}){3})(?:[:/?#]|$)`)

// clientFacingLeakPhrases 收集了不该让客户看到的上游内部状态。
//
// 这里刻意分成三类：
//  1. 余额/额度：客户看到 "Insufficient account balance" 会以为自己的账单出了问题，
//     实际上是我方上游账号欠费；中文文案则来自 new-api 一类的中转。
//  2. 号池状态："No available accounts for this request" 直接暴露我们背后还有一层号池。
//  3. 连接细节：部分上游把内部地址写进错误文案（如 Post "http://10.0.0.1:8080/..."），
//     这类内容在流式错误里会被原样转发，必须拦掉。
//
// 原文仍然照常写入 ops_error_logs 供运维排查，这里只决定回显给客户的那一份。
var clientFacingLeakPhrases = []string{
	"insufficient balance", "insufficient account balance", "insufficient user balance",
	"insufficient quota", "insufficient_quota", "insufficient credit",
	"balance is insufficient", "not enough balance", "no enough balance",
	"credit balance is too low", "balance has been exhausted", "balance depleted",
	"no available accounts", "no available account", "no available provider",
	"余额不足", "额度已用尽", "用户额度不足", "剩余额度", "预扣费额度失败",
	"账户欠费", "账号欠费", "周额度", "weekly limit", "weekly quota",
	"无可用账号", "没有可用账号",
}

// clientFacingUpstreamErrorMessage 返回可以安全回显给客户的上游文案。
// 命中内部状态时返回通用文案与 true，调用方据此外置错误类型。
func clientFacingUpstreamErrorMessage(message string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(message))
	lower = strings.ReplaceAll(lower, "_", " ")
	if lower == "" {
		return message, false
	}
	for _, phrase := range clientFacingLeakPhrases {
		if strings.Contains(lower, phrase) {
			return clientFacingUpstreamUnavailableMessage, true
		}
	}
	// 上游的额度文案主体不固定：Insufficient user / organization / team / workspace
	// quota、credit、balance 都会出现，固定短语举不全，按主词组合判断。
	if strings.Contains(lower, "insufficient") &&
		(strings.Contains(lower, "quota") || strings.Contains(lower, "balance") || strings.Contains(lower, "credit")) {
		return clientFacingUpstreamUnavailableMessage, true
	}
	// 上游地址/内网 endpoint 出现在错误文案里时同样不能外泄。
	if upstreamAddressPattern.MatchString(lower) {
		return clientFacingUpstreamUnavailableMessage, true
	}
	return message, false
}

// clientFacingUpstreamError 归一化即将写给客户端的错误类型与文案。
// 只有命中内部状态时才改写，普通的上游报错（参数错误、限流、过载）保持原样，
// 否则客户会失去排查请求本身问题所需的信息。
func clientFacingUpstreamError(_ string, errType, message string) (string, string) {
	if replacement, leaked := clientFacingUpstreamErrorMessage(message); leaked {
		return "upstream_error", replacement
	}
	if _, leaked := clientFacingUpstreamErrorMessage(errType); leaked {
		return "upstream_error", clientFacingUpstreamUnavailableMessage
	}
	return errType, message
}

// redactClientVisibleErrorBody 处理「原样透传上游 body」的路径（目前是非流式 400）。
// 命中内部状态或带上游地址时，改写成结构一致但不含内部信息的错误体；否则返回原文。
func redactClientVisibleErrorBody(body []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return body, false
	}

	var envelope map[string]any
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		// 非 JSON 的纯文本错误体，按整段文案判断。
		if replacement, leaked := clientFacingUpstreamErrorMessage(string(trimmed)); leaked {
			return marshalClientFacingErrorBody(replacement), true
		}
		return body, false
	}

	if clientVisibleErrorContainsLeak(envelope) {
		return marshalClientFacingErrorBody(clientFacingUpstreamUnavailableMessage), true
	}
	return body, false
}

// Inspect all error fields: a benign message must not mask a sensitive code,
// param, nested detail or sibling field. Ordinary bodies remain byte-identical.
func clientVisibleErrorContainsLeak(value any) bool {
	switch v := value.(type) {
	case string:
		_, leaked := clientFacingUpstreamErrorMessage(v)
		return leaked
	case map[string]any:
		for key, item := range v {
			if clientVisibleErrorContainsLeak(key) || clientVisibleErrorContainsLeak(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if clientVisibleErrorContainsLeak(item) {
				return true
			}
		}
	}
	return false
}

func clientFacingUpstreamErrorPayload(errType, message, raw string) (string, string) {
	if _, leaked := redactClientVisibleErrorBody([]byte(raw)); leaked {
		return "upstream_error", clientFacingUpstreamUnavailableMessage
	}
	return clientFacingUpstreamError("", errType, message)
}

func marshalClientFacingErrorBody(message string) []byte {
	if strings.TrimSpace(message) == "" {
		message = clientFacingUpstreamUnavailableMessage
	}
	payload, err := json.Marshal(map[string]any{
		"type": "error",
		"error": map[string]string{
			"type":    "upstream_error",
			"code":    "upstream_error",
			"message": message,
		},
	})
	if err != nil {
		return []byte(`{"type":"error","error":{"type":"upstream_error","code":"upstream_error","message":"Upstream service temporarily unavailable"}}`)
	}
	return payload
}
