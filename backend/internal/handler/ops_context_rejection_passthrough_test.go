package handler

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpsContextRejectionKeepsFinalEvidenceAfterPassthrough(t *testing.T) {
	const message = "prompt is too long: 215123 tokens > 200000 maximum"
	const detail = `{"error":{"type":"invalid_request_error","code":"context_too_large","message":"` + message + `"}}`
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream_%t", stream), func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 4)
			ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/messages", func(c *gin.Context) {
				setOpsRequestContext(c, "fixture-model", stream)
				// Earlier attempt data must not replace this final rejection.
				service.SetOpsUpstreamError(c, 503, "earlier attempt", "earlier detail")
				c.Set(service.OpsContextRejectionStatusKey, 502)
				c.Set(service.OpsContextRejectionDetailKey, detail)
				service.MarkOpsRequestScopedError(c, "invalid_request_error")
				service.MarkResponseCommitted(c)
				if stream {
					c.Header("Content-Type", "text/event-stream")
					c.Writer.WriteHeaderNow()
					service.MarkOpsStreamErrorValue(c, service.OpsStreamError{
						ErrType: "invalid_request_error", Code: "context_length_exceeded",
						Message: "Custom public text", IntendedStatus: 502, UpstreamStatus: 502, RequestScoped: true,
					})
					c.SSEvent("error", gin.H{"error": gin.H{"type": "upstream_error", "message": "Custom public text"}})
					c.Writer.Flush()
				} else {
					c.JSON(502, gin.H{"error": gin.H{"type": "upstream_error", "message": "Custom public text"}})
				}
			})
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/messages", nil))
			wantRows := int64(1)
			if stream {
				// Existing middleware also preserves the earlier attempt as a
				// separate recovered row; it is not a duplicate final failure.
				wantRows = 2
			}
			require.Equal(t, wantRows, OpsErrorLogQueueLength())
			entry := (<-opsErrorLogQueue).entry
			require.Equal(t, 502, entry.StatusCode)
			require.Equal(t, "client", entry.ErrorOwner)
			require.Equal(t, "request", entry.ErrorPhase)
			require.True(t, entry.IsBusinessLimited)
			require.Equal(t, "Custom public text", entry.ErrorMessage)
			require.NotNil(t, entry.UpstreamStatusCode)
			require.Equal(t, 502, *entry.UpstreamStatusCode)
			require.NotNil(t, entry.UpstreamErrorMessage)
			require.Equal(t, message, *entry.UpstreamErrorMessage)
			require.NotNil(t, entry.UpstreamErrorDetail)
			require.JSONEq(t, detail, *entry.UpstreamErrorDetail)
			require.Empty(t, entry.UpstreamErrors)
			if stream {
				recovered := (<-opsErrorLogQueue).entry
				require.Equal(t, http.StatusOK, recovered.StatusCode)
				require.Equal(t, "provider", recovered.ErrorOwner)
				require.Equal(t, "Recovered upstream error 503: earlier attempt", recovered.ErrorMessage)
			}
		})
	}
}
