package openaivideo

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"math"
	"strings"

	"github.com/MoeForge/moego/ojson"
)

const (
	// Limit time independently of the frame count: 12 frames at 0.01 fps
	// could otherwise request twenty minutes of sound in a single call.
	maxAudioWindowSeconds = 30
	maxAudioClipBytes     = 4 << 20
	// DefaultMaxTurnAudioBytes bounds retained base64 data URLs across all
	// reads. They are also charged to the shared working lease and replay doc.
	DefaultMaxTurnAudioBytes = 8 << 20
	audioURLPrefix           = "data:audio/wav;base64,"
)

var (
	// ErrAudioUnavailable means the requested soundtrack was absent. Never
	// continue a caller's audiovisual request with only images.
	ErrAudioUnavailable = NewTurnError("video_read requested audio but video_view returned no audio track")
	// ErrAudioSilent is limited to digital silence. Quiet speech is valid.
	ErrAudioSilent  = NewTurnError("video_view returned only silent audio samples for the requested window")
	errAudioInvalid = NewTurnError("video_read requires one valid PCM16 WAV audio clip within the requested window")
	errAudioBudget  = NewTurnError("video audio byte budget exceeded")
	errAudioWindow  = NewTurnError("video_read audio requires a positive window of at most 30 seconds")
)

type audioEnabledKey struct{}
type audioSelection struct {
	enabled bool
	missing bool
}
type audioBudgetKey struct{}

// WithAudio requests synchronized sound in addition to frames. The default is
// frames only. This opt-in is set by the authenticated caller, not by the model.
func WithAudio(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, audioEnabledKey{}, audioSelection{enabled: enabled})
}

// WithAutoAudio keeps strict audio checks unless the staged MP4 is known
// to contain no audio track. The choice applies to every window of this turn.
func WithAutoAudio(ctx context.Context) context.Context {
	missing := fileFromContext(ctx).noAudio
	return context.WithValue(ctx, audioEnabledKey{}, audioSelection{enabled: !missing, missing: missing})
}

func audioMissing(ctx context.Context) bool {
	selection, _ := ctx.Value(audioEnabledKey{}).(audioSelection)
	return selection.missing
}

func audioEnabled(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	selection, _ := ctx.Value(audioEnabledKey{}).(audioSelection)
	return selection.enabled
}

func audioBudget(ctx context.Context) int {
	if !audioEnabled(ctx) {
		return 0
	}
	if remaining, ok := ctx.Value(audioBudgetKey{}).(int); ok {
		return min(remaining, maxAudioClipBytes)
	}
	return maxAudioClipBytes
}

func checkAudioWindow(start, end float64) error {
	if !(start >= 0 && end > start && end <= 36000 && end-start <= maxAudioWindowSeconds) {
		return errAudioWindow
	}
	return nil
}

// audioBlock extracts exactly one MCP AudioContent block. An additional
// independent clip has no unambiguous timestamp, so don't silently discard it.
func audioBlock(content ojson.Result, limit int, window float64, lease *WorkingLease) (string, error) {
	var data string
	for _, block := range content.Array() {
		if block.Get("type").String() != "audio" {
			continue
		}
		raw := block.Get("data")
		if data != "" || raw.Type != ojson.String || raw.Str == "" {
			return "", errAudioInvalid
		}
		switch strings.ToLower(block.Get("mimeType").String()) {
		case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave":
		default:
			return "", errAudioInvalid
		}
		data = raw.Str
	}
	if data == "" {
		return "", ErrAudioUnavailable
	}
	if _, err := checkedWAVDuration(data, limit, window); err != nil {
		return "", err
	}
	if err := lease.AddFrameBytes(int64(len(audioURLPrefix) + len(data))); err != nil {
		return "", err
	}
	return audioURLPrefix + data, nil
}

// Validate the entire encoding, lengths and PCM layout without materializing a
// second full clip. video_view emits mono 24 kHz PCM16 with a RIFF/WAVE header.
func checkedWAVDuration(data string, limit int, window float64) (float64, error) {
	if len(data)+len(audioURLPrefix) > min(limit, maxAudioClipBytes) {
		return 0, errAudioBudget
	}
	if !validStdBase64(data) {
		return 0, errAudioInvalid
	}
	size := base64.StdEncoding.DecodedLen(len(data)) - (len(data) - len(strings.TrimRight(data, "=")))
	dec := base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(data))
	var hdr [12]byte
	le := binary.LittleEndian
	if _, err := io.ReadFull(dec, hdr[:]); err != nil || string(hdr[:4]) != "RIFF" || string(hdr[8:]) != "WAVE" {
		return 0, errAudioInvalid
	}
	// FFmpeg can't seek back through a pipe. Only accept its paired unknown
	// RIFF/data sizes and derive the final, aligned PCM length from the bytes.
	riffSize := le.Uint32(hdr[4:])
	streamed := riffSize == math.MaxUint32
	if !streamed && int64(riffSize)+8 != int64(size) {
		return 0, errAudioInvalid
	}
	var rate, align int64
	var seconds float64
	remaining := int64(size) - 12
	for chunks := 0; remaining > 0; chunks++ {
		if chunks >= 128 || remaining < 8 {
			return 0, errAudioInvalid
		}
		if _, err := io.ReadFull(dec, hdr[:8]); err != nil {
			return 0, errAudioInvalid
		}
		n := int64(le.Uint32(hdr[4:8]))
		if streamed && string(hdr[:4]) == "data" {
			if n != math.MaxUint32 {
				return 0, errAudioInvalid
			}
			n = remaining - 8
		}
		skip := n + n%2
		remaining -= 8 + skip
		if remaining < 0 {
			return 0, errAudioInvalid
		}
		switch string(hdr[:4]) {
		case "fmt ":
			var f [16]byte
			if rate != 0 || n < 16 {
				return 0, errAudioInvalid
			}
			if _, err := io.ReadFull(dec, f[:]); err != nil {
				return 0, errAudioInvalid
			}
			skip -= 16
			rate = int64(le.Uint32(f[4:]))
			align = 2 * int64(le.Uint16(f[2:]))
			if le.Uint16(f[:]) != 1 || le.Uint16(f[14:]) != 16 ||
				(align != 2 && align != 4) || int64(le.Uint16(f[12:])) != align ||
				rate < 8000 || rate > 48000 || int64(le.Uint32(f[8:])) != rate*align {
				return 0, errAudioInvalid
			}
		case "data":
			if seconds != 0 || rate == 0 || n == 0 || n%align != 0 {
				return 0, errAudioInvalid
			}
			seconds = float64(n) / float64(rate*align)
			// Tolerate a single codec packet at window boundaries. Shorter
			// clips are expected when the requested interval crosses EOF.
			if seconds < 0.025 || seconds > math.Min(window, maxAudioWindowSeconds)+0.05 {
				return 0, errAudioInvalid
			}
			// Inspect only PCM samples, never WAV headers or metadata. Read
			// the remaining data through the decoder even after finding sound.
			var buf [4096]byte
			audible := false
			for skip > 0 && !audible {
				chunk := buf[:min(int64(len(buf)), skip)]
				if _, err := io.ReadFull(dec, chunk); err != nil {
					return 0, errAudioInvalid
				}
				skip -= int64(len(chunk))
				for _, b := range chunk {
					if b != 0 {
						audible = true
						break
					}
				}
			}
			if !audible {
				return 0, ErrAudioSilent
			}
		}
		if _, err := io.CopyN(io.Discard, dec, skip); err != nil {
			return 0, errAudioInvalid
		}
	}
	if seconds == 0 {
		return 0, errAudioInvalid
	}
	return seconds, nil
}
