package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/tidwall/gjson"
)

// Buffers live on the downstream socket, not an account or pooled upstream
// connection. Convert to the equivalent inline input *before* admission so
// both native WS and HTTP bridges see the same immutable turn on retry.
type wsAudioKey struct{ lane, id string }
type wsAudioClip struct {
	format  json.RawMessage
	mime    string
	rate    int
	data    []byte
	expires int64
}
type wsAudioContextKey struct{}
type wsAudioBuffers struct {
	limit int64
	clips map[wsAudioKey]*wsAudioClip
	// Only the reader touches clips. The handler signals completed turns.
	mu       sync.Mutex
	inflight []int
	total    int
}

func WithOpenAIWSAudio(ctx context.Context, limit int64) context.Context {
	return context.WithValue(ctx, wsAudioContextKey{}, &wsAudioBuffers{limit: limit})
}

func FinishOpenAIWSAudioTurn(ctx context.Context) {
	if b, _ := ctx.Value(wsAudioContextKey{}).(*wsAudioBuffers); b != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		if len(b.inflight) > 0 {
			b.total -= b.inflight[0]
			b.inflight = b.inflight[1:]
		}
	}
}

func readOpenAIWSMediaFrame(ctx context.Context, conn *coderws.Conn) (coderws.MessageType, []byte, error) {
	buffers, _ := ctx.Value(wsAudioContextKey{}).(*wsAudioBuffers)
	for {
		kind, payload, err := conn.Read(context.Background())
		if err != nil || buffers == nil {
			return kind, payload, err
		}
		output, ack, err := buffers.process(payload, time.Now().Unix())
		if err != nil {
			ack = map[string]any{"type": "error", "error": map[string]string{"type": "invalid_request_error", "code": "invalid_audio_buffer", "message": err.Error()}}
			if stream := gjson.GetBytes(payload, "stream_id"); stream.Type == gjson.String && len(stream.Str) <= 256 {
				ack["stream_id"] = stream.Str
			}
		}
		if ack == nil {
			return kind, output, nil
		}
		data, _ := json.Marshal(ack)
		writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = conn.Write(writeCtx, coderws.MessageText, data)
		cancel()
		if err != nil {
			return 0, nil, err
		}
	}
}

func (b *wsAudioBuffers) process(body []byte, now int64) ([]byte, map[string]any, error) {
	root := parseRawJSONView(body)
	typ := root.Get("type").String()
	control := strings.HasPrefix(typ, "content_part_buffer.")
	if !control && typ != "response.create" && typ != "" {
		return body, nil, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, clip := range b.clips {
		if now >= clip.expires {
			b.total -= len(clip.data)
			delete(b.clips, id)
		}
	}
	if control {
		if len(body) > 512<<10 || !openAIEncryptedJSONUnambiguous(body) {
			return nil, nil, errors.New("invalid or oversized audio control event")
		}
		ack, err := b.control(root, typ, now)
		return nil, ack, err
	}
	var size int
	if bytes.Contains(body, []byte("content_part_buffer_reference")) || bytes.Contains(body, []byte(`\u`)) {
		var err error
		body, size, err = b.expand(body, root)
		if err != nil {
			return nil, nil, err
		}
	}
	// Keep non-audio turns in order when a client pipelines frames. No
	// per-turn growth for connections which never use the buffer protocol.
	if size > 0 || len(b.inflight) > 0 {
		b.inflight = append(b.inflight, size)
	}
	return body, nil, nil
}

func (b *wsAudioBuffers) control(root gjson.Result, typ string, now int64) (map[string]any, error) {
	lane, id := root.Get("stream_id"), root.Get("buffer_id")
	if id.Type != gjson.String || id.Str == "" || len(id.Str) > 256 || (lane.Exists() && (lane.Type != gjson.String || len(lane.Str) > 256)) {
		return nil, errors.New("invalid audio buffer or stream ID")
	}
	key := wsAudioKey{strings.Clone(lane.Str), strings.Clone(id.Str)}
	clip := b.clips[key]
	ack := map[string]any{"buffer_id": id.Str}
	if lane.Exists() {
		ack["stream_id"] = lane.Str
	}
	switch typ {
	case "content_part_buffer.create":
		if len(b.clips) >= 16 || clip != nil {
			return nil, errors.New("audio buffer already exists or live buffer limit exceeded")
		}
		format := root.Get("content.format")
		if root.Get("content.type").Str != "input_audio" || len(format.Raw) > 256 {
			return nil, errors.New("expected input_audio with format")
		}
		clip = &wsAudioClip{format: json.RawMessage(format.Raw), mime: strings.Clone(format.Get("type").Str)}
		rate := format.Get("sample_rate")
		switch clip.mime {
		case "audio/pcm":
			if rate.Type != gjson.Number || rate.Float() != float64(rate.Int()) || rate.Int() < 8000 || rate.Int() > 48000 {
				return nil, errors.New("invalid PCM sample rate")
			}
			clip.rate = int(rate.Int())
		case "audio/wav", "audio/mpeg", "audio/mp4", "audio/webm", "audio/ogg":
			if rate.Exists() {
				return nil, errors.New("omit sample_rate for encoded audio")
			}
		default:
			return nil, errors.New("unsupported audio format")
		}
		if b.clips == nil {
			b.clips = make(map[wsAudioKey]*wsAudioClip)
		}
		b.clips[key] = clip
		ack["content"] = map[string]any{"type": "input_audio", "format": clip.format}
		ack["type"] = "content_part_buffer.created"
	case "content_part_buffer.append":
		if clip == nil {
			return nil, errors.New("unknown or expired audio buffer")
		}
		chunk, err := base64.StdEncoding.Strict().DecodeString(root.Get("data").Str)
		if err != nil || len(chunk) == 0 || len(chunk) > 256<<10 {
			return nil, errors.New("invalid or oversized base64 audio chunk")
		}
		n := len(clip.data) + len(chunk)
		if b.total+len(chunk) > 64<<20 || len(clip.prefix())+base64.StdEncoding.EncodedLen(n) > 50<<20 || (clip.rate > 0 && n > clip.rate*2*1200) {
			return nil, errors.New("audio buffer size limit exceeded")
		}
		clip.data = append(clip.data, chunk...)
		b.total += len(chunk)
		ack["type"] = "content_part_buffer.appended"
	case "content_part_buffer.delete":
		if clip == nil {
			return nil, errors.New("unknown or expired audio buffer")
		}
		b.total -= len(clip.data)
		delete(b.clips, key)
		ack["type"] = "content_part_buffer.deleted"
		return ack, nil
	default:
		return nil, errors.New("unsupported audio buffer event")
	}
	clip.expires = now + 300
	ack["expires_at"] = clip.expires
	return ack, nil
}

func (clip *wsAudioClip) prefix() string { return "data:" + clip.mime + ";base64," }

func (b *wsAudioBuffers) expand(body []byte, root gjson.Result) ([]byte, int, error) {
	type replacement struct {
		key        wsAudioKey
		start, end int
	}
	var edits []replacement
	seen := map[wsAudioKey]bool{}
	lane := root.Get("stream_id")
	invalid := false
	eachFilePart(root.Get("input"), func(msg gjson.Result) {
		eachFilePart(msg.Get("content"), func(part gjson.Result) {
			if part.Get("type").Str != "content_part_buffer_reference" {
				return
			}
			id := part.Get("buffer_id")
			key := wsAudioKey{strings.Clone(lane.Str), strings.Clone(id.Str)}
			clip := b.clips[key]
			if msg.Get("role").Str != "user" || (msg.Get("type").Exists() && msg.Get("type").Str != "message") || id.Type != gjson.String || len(part.Map()) != 2 || seen[key] || clip == nil || len(clip.data) == 0 || (clip.rate != 0 && len(clip.data)%2 != 0) {
				invalid = true
				return
			}
			seen[key] = true
			edits = append(edits, replacement{key, part.Index, part.Index + len(part.Raw)})
		})
	})
	if invalid {
		return nil, 0, errors.New("invalid, empty, duplicate or expired audio buffer reference")
	}
	if len(edits) == 0 {
		return body, 0, nil
	}
	if (lane.Exists() && lane.Type != gjson.String) || root.Get("type").Str != "response.create" || !openAIEncryptedJSONUnambiguous(body) {
		return nil, 0, errors.New("invalid buffered response.create")
	}
	n := 0
	for _, size := range b.inflight {
		if size != 0 {
			n++
		}
	}
	if n >= 16 {
		return nil, 0, errors.New("too many in-flight audio turns")
	}
	var out []byte
	pos, size := 0, 0
	for _, e := range edits {
		clip := b.clips[e.key]
		if e.start < pos || e.end > len(body) || int64(len(out)+e.start-pos+base64.StdEncoding.EncodedLen(len(clip.data))) > b.limit {
			return nil, 0, errors.New("expanded request exceeds websocket limit")
		}
		out = append(out, body[pos:e.start]...)
		out = append(out, `{"type":"input_audio","audio_url":"`...)
		out = append(out, clip.prefix()...)
		out = base64.StdEncoding.AppendEncode(out, clip.data)
		out = append(out, `","format":`...)
		out = append(out, clip.format...)
		out = append(out, '}')
		size += len(clip.data)
		pos = e.end
	}
	if int64(len(out)+len(body)-pos) > b.limit {
		return nil, 0, errors.New("expanded request exceeds websocket limit")
	}
	for _, e := range edits {
		delete(b.clips, e.key)
	}
	return append(out, body[pos:]...), size, nil
}
