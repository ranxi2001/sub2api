//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAnthropicPayloadPassiveUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, body    string
		unknown       bool
		input, output int
	}{
		{"missing", "data: invalid\r\n\r\n", true, 0, 0},
		{"explicit_zero", "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}\n\n", false, 0, 0},
		{"measured_without_terminal", "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":11,\"output_tokens\":0}}}\r\n\r\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":7}}\r\n\r\n", false, 11, 7},
		{"multiline", "data: {\"type\":\"message_start\",\n" + "data: \"message\":{\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}}\n\n", false, 3, 2},
		{"over_observation_budget", "data: " + strings.Repeat("x", anthropicPayloadObservationLimit+1) + "\n\n", true, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(tc.body))}
			svc := &GatewayService{}
			result, err := svc.relayAnthropicPayload(c.Request.Context(), resp, c, &Account{}, true, time.Now())
			require.NoError(t, err)
			require.Equal(t, tc.body, rec.Body.String())
			require.Equal(t, tc.unknown, result.usageUnavailable)
			require.Equal(t, tc.input, result.usage.InputTokens)
			require.Equal(t, tc.output, result.usage.OutputTokens)
		})
	}
}

func TestAnthropicPayloadUnknownUsageCannotSettle(t *testing.T) {
	// Nil dependencies deliberately catch any attempt to create a success ledger
	// or debit before the unknown-usage guard.
	svc := &GatewayService{}
	err := svc.RecordUsage(context.Background(), &RecordUsageInput{Result: &ForwardResult{UsageUnavailable: true}})
	require.ErrorContains(t, err, "upstream usage unavailable")

	cache := newMemInflightCache(1)
	billing := newInflightSvc(t, cache, 60)
	reservation, err := billing.ReserveInflight(context.Background(), &User{ID: 1}, nil, nil, 0.9)
	require.NoError(t, err)
	require.NotNil(t, reservation)
	reservation.HoldUntilExpiry()
	reservation.HandlerDone()
	require.Equal(t, 1, cache.count(), "unknown metering must not release reserved headroom as settled")
	_, err = billing.ReserveInflight(context.Background(), &User{ID: 1}, nil, nil, 0.9)
	require.ErrorIs(t, err, ErrInsufficientBalance)
}
