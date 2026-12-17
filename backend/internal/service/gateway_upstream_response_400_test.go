//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// shouldFailoverOn400 决定 Anthropic 原生路径的 400 是否值得换号重试。
// 这里锁定两类行为：
//  1. 兼容型上游返回的「The request could not be processed. Please check the
//     request parameters.」属于账号级失败，必须允许切换（与 OpenAI 路径一致）；
//  2. 真正的参数错误（例如 max_tokens 超限、非法 model）不能被误判为可切换，
//     否则同一条错误请求会在所有账号上循环重试。
func TestShouldFailoverOn400_GenericUnprocessableRequest(t *testing.T) {
	svc := &GatewayService{}

	bodies := map[string][]byte{
		// 实际观测到的上游响应体形态（anthropic 风格）
		"anthropic error envelope": []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"The request could not be processed. Please check the request parameters."}}`),
		// 大小写不敏感
		"lowercase": []byte(`{"error":{"message":"the request could not be processed. please check the request parameters."}}`),
		// message 里塞了整个 JSON 字符串
		"nested json string": []byte(`{"error":{"message":"{\"error\":{\"message\":\"The request could not be processed. Please check the request parameters.\"}}"}}`),
		// 中转型上游自身后端不可用时回的裸 400，无任何诊断字段
		"bare upstream request failed": []byte(`{"error":{"code":"upstream_error","message":"Upstream request failed","type":"invalid_request_error"}}`),
	}

	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			require.True(t, svc.shouldFailoverOn400(body), "should failover for %s", name)
		})
	}
}

func TestShouldFailoverOn400_RealParameterErrorsStay(t *testing.T) {
	svc := &GatewayService{}

	bodies := map[string][]byte{
		"max_tokens too large": []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: 9999999 > 64000, which is the maximum allowed number of output tokens"}}`),
		"invalid model":        []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"model: unknown model id"}}`),
		"empty body":           []byte(``),
		"no message field":     []byte(`{"type":"error","error":{"type":"invalid_request_error"}}`),
		// 同样的文案但 code 不是 upstream_error：说明是请求本身的错误，
		// 不能当成账号级失败去别的号上重试。
		"same message wrong code": []byte(`{"error":{"code":"invalid_request_error","message":"Upstream request failed","type":"invalid_request_error"}}`),
	}

	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			require.False(t, svc.shouldFailoverOn400(body), "must not failover for %s", name)
		})
	}
}

// 上游号池无可用账号以 400 返回 "No available accounts" 时是账号级故障，
// 必须换号 failover，不能把 400 透传给下游（下游无法兜底）。
func TestShouldFailoverOn400_NoAvailableAccounts(t *testing.T) {
	svc := &GatewayService{}
	bodies := map[string][]byte{
		"anthropic envelope": []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"No available accounts"}}`),
		"with detail":        []byte(`{"error":{"message":"No available accounts: no available accounts supporting model: claude-opus-5-5"}}`),
		"lowercase":          []byte(`{"error":{"message":"no available accounts"}}`),
		"openai envelope":    []byte(`{"error":{"code":"upstream_error","message":"No available accounts","type":"invalid_request_error"}}`),
		"plain text":         []byte(`No available accounts`),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			require.True(t, isNoAvailableAccountsBody(body), "should detect %s", name)
			require.True(t, svc.shouldFailoverOn400(body), "should failover for %s", name)
		})
	}
}

func TestNoAvailableAccountsBody_NoFalsePositives(t *testing.T) {
	bodies := map[string][]byte{
		"parameter error": []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: 9999999 > 64000"}}`),
		// 请求内容回显里出现该短语不能误触发：结构化 JSON 只看错误信息字段
		"echoed content": []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"messages.0.content: invalid"},"request":{"messages":[{"role":"user","content":"No available accounts"}]}}`),
		"empty":          []byte(``),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			require.False(t, isNoAvailableAccountsBody(body), "must not detect %s", name)
		})
	}
}
