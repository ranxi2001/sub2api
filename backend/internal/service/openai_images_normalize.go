package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// AccountExtraImagesNormalizeResponse is separate from URL backfill: existing accounts can
// legitimately speak other response dialects and must keep their old behavior.
const AccountExtraImagesNormalizeResponse = "images_normalize_response"

func (s *OpenAIGatewayService) handleOpenAIImagesNonStreamingResponse(
	ctx context.Context, resp *http.Response, c *gin.Context, account *Account, parsed *OpenAIImagesRequest,
) (OpenAIUsage, int, []string, error) {
	body, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return OpenAIUsage{}, 0, nil, err
	}
	strict := account != nil && account.Platform == PlatformOpenAI && account.Type == AccountTypeAPIKey &&
		parsed != nil && !parsed.Stream && account.getExtraBool(AccountExtraImagesNormalizeResponse)
	if strict {
		body, err = s.normalizeImagesResponse(ctx, c, account, parsed, resp, body)
		if err != nil {
			// Return no result before the requested-n billing fallback or any
			// success headers. A 2xx alone is not evidence of a delivered image.
			return OpenAIUsage{}, 0, nil, err
		}
	} else {
		body = s.backfillOpenAIImagesB64JSON(ctx, account, parsed, body)
	}

	responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	contentType := "application/json"
	if strict {
		c.Writer.Header().Del("Content-Length")
		c.Writer.Header().Del("Content-Encoding")
	} else if s.cfg != nil && !s.cfg.Security.ResponseHeaders.Enabled {
		if upstreamType := resp.Header.Get("Content-Type"); upstreamType != "" {
			contentType = upstreamType
		}
	}
	c.Header("Content-Type", contentType)
	if strict && strings.TrimSpace(c.GetHeader("X-Image-Usage")) == "billing" {
		// The settlement writer spools the response before charging. Do not
		// hand back a billable result if it could not retain the image.
		c.Status(resp.StatusCode)
		if n, writeErr := c.Writer.Write(body); writeErr != nil || n != len(body) {
			return OpenAIUsage{}, 0, nil, rejectInvalidImageResponse(c, resp)
		}
	} else {
		c.Data(resp.StatusCode, contentType, body)
	}

	usage, _ := extractOpenAIUsageFromJSONBytes(body)
	counter := newOpenAIImageOutputCounter()
	if strict {
		// Only data[] was validated, not an additional Responses-style output.
		counter.addDataArray(gjson.GetBytes(body, "data"))
	} else {
		counter.AddJSONResponse(body)
	}
	return usage, counter.Count(), counter.Sizes(), nil
}

func (s *OpenAIGatewayService) normalizeImagesResponse(
	ctx context.Context, c *gin.Context, account *Account, parsed *OpenAIImagesRequest, resp *http.Response, body []byte,
) ([]byte, error) {
	reject := func() ([]byte, error) {
		return nil, rejectInvalidImageResponse(c, resp)
	}
	if (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated) || !json.Valid(body) {
		return reject()
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() || !uniqueImageFields(root) {
		return reject()
	}
	if problem := root.Get("error"); problem.Type != gjson.Null {
		// Only a standalone, explicit refusal is safe to replay. Do not
		// infer rejection from free text, missing fields, or a mixed result.
		if resp.StatusCode == http.StatusOK && isImageBalanceRefusalOnly(root, problem) {
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
				UpstreamStatusCode: resp.StatusCode, UpstreamRequestID: resp.Header.Get("x-request-id"),
				Kind: "failover", Message: OpenAIImagesInsufficientBalanceMessage,
			})
			s.coolOpenAIImagesInsufficientBalance(ctx, account)
			return nil, newOpenAIImagesInsufficientBalanceFailoverError(http.StatusPaymentRequired, resp.Header,
				[]byte(`{"error":{"code":"insufficient_balance"}}`))
		}
		// A request-scoped rejection is not an unhealthy upstream or a
		// reason to try a different provider. Never echo provider text.
		if problem.IsObject() && openAIImagesSSEErrorStatus(problem.Get("type").Str, problem.Get("code").Str) == http.StatusBadRequest {
			failure := &OpenAIImagesUpstreamError{
				StatusCode: http.StatusBadRequest, ErrorType: "invalid_request_error",
				Code: "invalid_image_request", Message: "The image request was rejected",
				UpstreamRequestID: resp.Header.Get("x-request-id"),
			}
			if IsOpenAIImagesSafetyRefusal(&OpenAIImagesUpstreamError{StatusCode: http.StatusBadRequest, Code: problem.Get("code").Str}) {
				failure.Code = "content_policy_violation"
			}
			return nil, writeNormalizedImageError(c, resp, failure)
		}
		return reject()
	}
	data := root.Get("data")
	if !data.IsArray() || root.Get("errors").Type != gjson.Null || !completedImagesStatus(root) {
		return reject()
	}

	// Bound both the total expansion and the number of remote fetches even
	// when the upstream ignores n. Keep completed siblings of a broken item.
	limit := resolveUpstreamResponseReadLimit(s.cfg)
	ctx, cancel := context.WithTimeout(ctx, openAIImageURLDownloadTimeout)
	defer cancel()
	var items []string
	var size int64
	var attempts int
	unchanged := true
	data.ForEach(func(_, item gjson.Result) bool {
		attempts++
		if attempts > 16 || len(items) >= max(1, parsed.N) || ctx.Err() != nil {
			unchanged = false
			return false
		}
		raw := s.normalizedImageItem(ctx, account, item, parsed)
		unchanged = unchanged && raw == item.Raw
		if raw != "" {
			size += int64(len(raw)) + 1
			if size > limit {
				return false
			}
			items = append(items, raw)
		}
		return true
	})
	if len(items) == 0 || size > limit {
		return reject()
	}
	normalized := body
	var err error
	if !unchanged {
		// Avoid building and copying an intermediate array for large results.
		if int64(len(body)-len(data.Raw))+size+1 > limit {
			return reject()
		}
		normalized = make([]byte, 0, len(body)-len(data.Raw)+int(size)+1)
		normalized = append(normalized, body[:data.Index]...)
		normalized = append(normalized, '[')
		for i, item := range items {
			if i > 0 {
				normalized = append(normalized, ',')
			}
			normalized = append(normalized, item...)
		}
		normalized = append(normalized, ']')
		normalized = append(normalized, body[data.Index+len(data.Raw):]...)
	}
	created := root.Get("created")
	if ts, parseErr := strconv.ParseInt(created.Raw, 10, 64); parseErr != nil || ts <= 0 {
		normalized, err = sjson.SetBytes(normalized, "created", time.Now().Unix())
	}
	if err != nil || int64(len(normalized)) > limit {
		return reject()
	}
	return normalized, nil
}

func completedImagesStatus(item gjson.Result) bool {
	switch strings.ToLower(strings.TrimSpace(item.Get("status").String())) {
	case "", "success", "succeeded", "completed", "done":
		return true
	}
	return false
}

// Reject ambiguous duplicate keys before using a first-match JSON reader.
// A downstream decoder could otherwise see a different image or error.
func uniqueImageFields(obj gjson.Result) bool {
	seen := make(map[string]bool)
	unique := true
	obj.ForEach(func(k, _ gjson.Result) bool {
		if seen[k.Str] || len(seen) >= 128 {
			unique = false
			return false
		}
		seen[k.Str] = true
		return true
	})
	return unique
}

func isImageBalanceRefusalOnly(root, problem gjson.Result) bool {
	if !problem.IsObject() || len(root.Raw) > 8192 || !uniqueImageFields(problem) {
		return false
	}
	fields := 0
	root.ForEach(func(_, _ gjson.Result) bool {
		fields++
		return fields == 1
	})
	if fields != 1 {
		return false
	}
	// Reject nested output/usage, even if a wrapper also reports balance.
	onlyError := true
	problem.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "code", "message", "type", "param":
			onlyError = value.Type == gjson.String || value.Type == gjson.Null
		default:
			onlyError = false
		}
		return onlyError
	})
	return onlyError && isOpenAIImagesInsufficientBalance([]byte(root.Raw))
}

func rejectInvalidImageResponse(c *gin.Context, resp *http.Response) error {
	problem := &OpenAIImagesUpstreamError{
		StatusCode: http.StatusBadGateway, ErrorType: "upstream_error", Code: "invalid_image_response",
		Message: "Upstream did not return a valid image response", UpstreamRequestID: resp.Header.Get("x-request-id"),
	}
	return writeNormalizedImageError(c, resp, problem)
}

func writeNormalizedImageError(c *gin.Context, resp *http.Response, problem *OpenAIImagesUpstreamError) error {
	setOpsUpstreamError(c, resp.StatusCode, problem.Message, "")
	if StopOpenAIImagesJSONKeepaliveCommitted(c) {
		MarkOpsStreamErrorValue(c, OpsStreamError{
			ErrType: problem.ErrorType, Code: problem.Code, Message: problem.Message, IntendedStatus: problem.StatusCode,
			CountTowardsSLA: problem.StatusCode >= 500, RequestScoped: problem.StatusCode == 400, NonStream: true,
		})
	} else if !c.Writer.Written() {
		c.Header("X-Should-Retry", "false")
	}
	writeOpenAIImagesUpstreamErrorResponse(c, problem)
	return problem
}
