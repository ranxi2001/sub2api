package openai_ws_v2

import (
	"context"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestRelayAudioUsageByTurn(t *testing.T) {
	client := newPassthroughTestFrameConn(nil, false)
	upstream := newPassthroughTestFrameConn([]passthroughTestFrame{
		{msgType: coderws.MessageText, payload: []byte(`{"type":"response.in_progress","response":{"usage":{"input_tokens":100,"input_tokens_details":{"audio_tokens":50,"cached_tokens":40,"cached_tokens_details":{"audio_tokens":20}}}}}`)},
		{msgType: coderws.MessageText, payload: []byte(`{"type":"response.completed","response":{"id":"one","usage":{"input_tokens":100,"output_tokens":30,"input_tokens_details":{"cached_tokens":40},"output_tokens_details":{"audio_tokens":12}}}}`)},
		{msgType: coderws.MessageText, payload: []byte(`{"type":"response.completed","response":{"id":"two","usage":{"input_tokens":10,"output_tokens":2}}}`)},
	}, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var turns []RelayTurnResult
	result, err := Relay(ctx, client, upstream, []byte(`{"type":"response.create","model":"x","input":[]}`), RelayOptions{OnTurnComplete: func(turn RelayTurnResult) { turns = append(turns, turn) }})
	require.Nil(t, err)
	require.Len(t, turns, 2)
	require.Equal(t, 50, turns[0].Usage.AudioInputTokens)
	require.Equal(t, 20, turns[0].Usage.AudioCacheReadTokens)
	require.True(t, turns[0].Usage.AudioCacheReadKnown)
	require.Equal(t, 12, turns[0].Usage.AudioOutputTokens)
	require.Zero(t, turns[1].Usage.AudioInputTokens)
	require.Zero(t, turns[1].Usage.AudioOutputTokens)
	require.Equal(t, 50, result.Usage.AudioInputTokens)
	require.Equal(t, 20, result.Usage.AudioCacheReadTokens)
	require.Equal(t, 12, result.Usage.AudioOutputTokens)
}

func TestRelayImageUsageExplicitCache(t *testing.T) {
	client := newPassthroughTestFrameConn(nil, false)
	upstream := newPassthroughTestFrameConn([]passthroughTestFrame{
		{msgType: coderws.MessageText, payload: []byte(`{"type":"response.completed","response":{"id":"image","usage":{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"image_tokens":60,"cached_tokens":30,"cached_tokens_details":{"image_tokens":20}},"output_tokens_details":{"image_tokens":8}}}}`)},
	}, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var turns []RelayTurnResult
	result, err := Relay(ctx, client, upstream, []byte(`{"type":"response.create","model":"x","input":[]}`), RelayOptions{OnTurnComplete: func(turn RelayTurnResult) { turns = append(turns, turn) }})
	require.Nil(t, err)
	require.Len(t, turns, 1)
	require.Equal(t, 60, turns[0].Usage.ImageInputTokens)
	require.Equal(t, 20, turns[0].Usage.ImageCacheReadTokens)
	require.Equal(t, 8, turns[0].Usage.ImageOutputTokens)
	require.Equal(t, 20, result.Usage.ImageCacheReadTokens)
}
