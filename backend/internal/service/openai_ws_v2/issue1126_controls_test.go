package openai_ws_v2

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestIssue1126BufferedRateLimitsDeliveryBoundary(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		name := "delivered"
		if rejected {
			name = "rejected"
		}
		t.Run(name, func(t *testing.T) {
			upstream := newPassthroughTestFrameConn([]passthroughTestFrame{
				{msgType: coderws.MessageText, payload: []byte(`{"type":"codex.rate_limits"}`)},
				{msgType: coderws.MessageText, payload: []byte(`{"type":"error","error":{"code":"usage_limit_reached"}}`)},
			}, true)
			state := &relayState{}
			state.turnWroteDownstream.Store(&atomic.Bool{})
			sentinel := errors.New("certified quota rejection")
			var delivered []string
			exit := make(chan relayExitSignal, 1)
			runUpstreamToClient(context.Background(), upstream,
				func(_ coderws.MessageType, payload []byte) error {
					delivered = append(delivered, gjson.GetBytes(payload, "type").String())
					return nil
				},
				time.Now(), time.Now, state, nil, nil,
				func(_ coderws.MessageType, payload []byte, wrote bool) error {
					require.False(t, wrote, "buffered controls have not been delivered")
					if rejected && gjson.GetBytes(payload, "type").String() == "error" {
						return sentinel
					}
					return nil
				}, nil, nil, nil, &atomic.Bool{}, nil, nil, func() {}, nil, exit, true)
			signal := <-exit
			if rejected {
				require.ErrorIs(t, signal.err, sentinel)
				require.Empty(t, delivered)
				require.False(t, signal.wroteDownstream)
			} else {
				require.Equal(t, []string{"codex.rate_limits", "error"}, delivered)
			}
		})
	}
}
