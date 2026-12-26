package middleware

import (
	"errors"
	"net"
	"net/http"
	"os"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Recovery converts panics into the project's standard JSON error envelope.
//
// It preserves Gin's broken-pipe handling by not attempting to write a response
// when the client connection is already gone.
func Recovery() gin.HandlerFunc {
	recovery := gin.CustomRecoveryWithWriter(gin.DefaultErrorWriter, func(c *gin.Context, recovered any) {
		// A Gin-written local error may still be withheld by the coordinator.
		// Recovering a cleanup/middleware panic must never authorize replay.
		service.APIKeyGroupFailoverFromContext(c.Request.Context()).Close()
		recoveredErr, _ := recovered.(error)
		// net/http must see this sentinel to reset an incomplete HTTP/2 stream
		// or close HTTP/1 without writing a terminating chunk.
		if errors.Is(recoveredErr, http.ErrAbortHandler) {
			panic(http.ErrAbortHandler)
		}

		if isBrokenPipe(recoveredErr) {
			if recoveredErr != nil {
				_ = c.Error(recoveredErr)
			}
			c.Abort()
			return
		}

		if c.Writer.Written() {
			c.Abort()
			return
		}

		response.ErrorWithDetails(
			c,
			http.StatusInternalServerError,
			infraerrors.UnknownMessage,
			infraerrors.UnknownReason,
			nil,
		)
		c.Abort()
	})
	return func(c *gin.Context) {
		recovery(c)
		// Gin records direct broken-pipe panics but bypasses our callback.
		if err := c.Errors.Last(); err != nil && isBrokenPipe(err.Err) {
			service.APIKeyGroupFailoverFromContext(c.Request.Context()).Close()
		}
	}
}

func isBrokenPipe(err error) bool {
	if err == nil {
		return false
	}

	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		return false
	}

	var syscallErr *os.SyscallError
	if !errors.As(opErr.Err, &syscallErr) {
		return false
	}

	msg := strings.ToLower(syscallErr.Error())
	return strings.Contains(msg, "broken pipe") || strings.Contains(msg, "connection reset by peer")
}
