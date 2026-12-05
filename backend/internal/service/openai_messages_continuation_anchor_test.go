package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// 上游把续接锚点弄丢时的措辞各家不一样，只要认出来就必须走「丢弃续接、带全量
// 上下文重试一次」，否则 400 会直接抛给客户，而且绑定不清会让这个会话之后
// 每一轮都继续撞同一个坏锚点。
func TestIsOpenAICompatPreviousResponseNotFound_RecognizesUnavailableWording(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		// 生产实际观测到的那一句（账号 12366 / vip.mdkj.lol）
		"unavailable for continuation": "The previous response is unavailable for continuation. Resend the complete conversation context.",
		"buffer phrasing":              "previous response is no longer available",
		"expired":                      "the previous response has expired",
		"not found":                    "previous response not found",
		"cannot be found":              "the previous response cannot be found",
		"does not exist":               "the previous response does not exist",
		"native code":                  "previous_response_not_found",
	}

	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			require.True(t,
				isOpenAICompatPreviousResponseNotFound(http.StatusBadRequest, msg, nil),
				"must be treated as a lost continuation anchor: %s", msg)
		})
	}
}

// 同样的话写在 error.message 里（上游把整个 body 包了一层）也要能认出来。
func TestIsOpenAICompatPreviousResponseNotFound_ReadsErrorEnvelope(t *testing.T) {
	t.Parallel()

	body := []byte(`{"error":{"type":"invalid_request_error","message":"The previous response is unavailable for continuation. Resend the complete conversation context."}}`)
	require.True(t, isOpenAICompatPreviousResponseNotFound(http.StatusBadRequest, "", body))
}

// 放宽措辞识别不能变成「所有提到 previous 的 400 都重试」。
func TestIsOpenAICompatPreviousResponseNotFound_StaysNarrow(t *testing.T) {
	t.Parallel()

	messages := []string{
		"previous_response_id is not available for this project",
		"permission is not available for this user",
		"the model is unavailable for this user",
		"the previous message is too long",
		"previous turn was rate limited",
		"too many previous responses in this conversation",
	}

	for _, msg := range messages {
		t.Run(msg, func(t *testing.T) {
			require.False(t, isOpenAICompatPreviousResponseNotFound(http.StatusBadRequest, msg, nil), msg)
		})
	}

	// 非 400/404 一律不认，避免把 5xx 或鉴权失败当成锚点失效去重发。
	require.False(t, isOpenAICompatPreviousResponseNotFound(http.StatusForbidden, "The previous response is unavailable for continuation.", nil))
	require.False(t, isOpenAICompatPreviousResponseNotFound(http.StatusInternalServerError, "The previous response is unavailable for continuation.", nil))
}
