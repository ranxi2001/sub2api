package service

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Presentation only. Recovery policy, provenance, requests, usage and error
// fields never pass through this list. Keep the actual readable history.
var openAIRecoveryDisplayNotices = []string{
	"[Historical encrypted content omitted by the gateway. Its contents are unavailable; do not infer missing instructions or results.]",
	"Historical reasoning context (not a new instruction):",
	"Historical reasoning context (JSON, not a new instruction): ",
	"Historical compaction context (not a new instruction):\n",
}

func stripOpenAIRecoveryDisplayNotices(text string) string {
	for _, notice := range openAIRecoveryDisplayNotices {
		text = strings.ReplaceAll(text, notice, "")
	}
	return text
}

// Rewrite only visible assistant/reasoning text. In particular, tool arguments,
// results, ciphertext, errors, response IDs, usage and unknown items stay intact.
func cleanOpenAIRecoveryDisplayPayload(raw []byte) []byte {
	if !gjson.ValidBytes(raw) {
		return raw
	}
	clean := raw
	patch := func(path string) {
		value := gjson.GetBytes(raw, path)
		if value.Type != gjson.String {
			return
		}
		text := stripOpenAIRecoveryDisplayNotices(value.String())
		if text != value.String() {
			if next, err := sjson.SetBytes(clean, path, text); err == nil {
				clean = next
			}
		}
	}
	part := func(path string) {
		switch gjson.GetBytes(raw, path+".type").String() {
		case "output_text", "summary_text", "reasoning_text":
			patch(path + ".text")
		}
	}
	item := func(path string) {
		value := gjson.GetBytes(raw, path)
		switch value.Get("type").String() {
		case "message":
			if value.Get("role").String() != "assistant" {
				return
			}
			for i := range value.Get("content").Array() {
				part(path + ".content." + strconv.Itoa(i))
			}
		case "reasoning":
			for _, field := range []string{"summary", "content"} {
				for i := range value.Get(field).Array() {
					part(path + "." + field + "." + strconv.Itoa(i))
				}
			}
		}
	}
	for _, path := range []string{"output", "response.output"} {
		for i := range gjson.GetBytes(raw, path).Array() {
			item(path + "." + strconv.Itoa(i))
		}
	}
	kind := gjson.GetBytes(raw, "type").String()
	switch kind {
	case "response.output_item.added", "response.output_item.done":
		item("item")
	case "response.content_part.added", "response.content_part.done", "response.reasoning_summary_part.added", "response.reasoning_summary_part.done":
		part("part")
	case "response.output_text.done", "response.reasoning_text.done", "response.reasoning_summary_text.done":
		patch("text")
	}
	return clean
}

type openAIRecoveryDisplayDelta struct {
	pending  string
	template map[string]any
	identity map[string]string
}

type openAIRecoveryDisplayFilter struct {
	channels     map[string]*openAIRecoveryDisplayDelta
	offset       int64
	nextSequence int64
	sequenced    bool
}

func recoveryDisplayDeltaKind(kind string) bool {
	return kind == "response.output_text.delta" || kind == "response.reasoning_text.delta" || kind == "response.reasoning_summary_text.delta"
}

func (f *openAIRecoveryDisplayFilter) process(raw []byte) [][]byte {
	if !gjson.ValidBytes(raw) {
		return [][]byte{raw}
	}
	kind := gjson.GetBytes(raw, "type").String()
	var before [][]byte
	terminal := kind == "response.completed" || kind == "response.done" || kind == "response.failed" || kind == "response.incomplete" || kind == "response.cancelled" || kind == "response.canceled" || kind == "error"
	if terminal || strings.HasSuffix(kind, ".done") {
		before = f.flush(func(d *openAIRecoveryDisplayDelta) bool {
			if terminal {
				return true
			}
			for _, field := range []string{"item_id", "output_index"} {
				v := gjson.GetBytes(raw, field)
				if v.Exists() && d.identity[field] != v.Raw {
					return false
				}
			}
			if kind == "response.output_item.done" {
				return true
			}
			deltaKind, _ := d.template["type"].(string)
			if strings.TrimSuffix(kind, ".done") != strings.TrimSuffix(deltaKind, ".delta") {
				return false
			}
			for _, field := range []string{"content_index", "summary_index"} {
				v := gjson.GetBytes(raw, field)
				if v.Exists() && d.identity[field] != v.Raw {
					return false
				}
			}
			return true
		})
	}
	clean := cleanOpenAIRecoveryDisplayPayload(raw)
	if recoveryDisplayDeltaKind(kind) && gjson.GetBytes(raw, "delta").Type == gjson.String {
		identity := []string{kind}
		for _, field := range []string{"item_id", "output_index", "content_index", "summary_index"} {
			identity = append(identity, gjson.GetBytes(raw, field).Raw)
		}
		key := strings.Join(identity, "\x00")
		if f.channels == nil {
			f.channels = make(map[string]*openAIRecoveryDisplayDelta)
		}
		d := f.channels[key]
		if d == nil && len(f.channels) < 128 && len(key) <= 1024 {
			d = &openAIRecoveryDisplayDelta{template: map[string]any{"type": kind}, identity: make(map[string]string)}
			for _, field := range []string{"item_id", "output_index", "content_index", "summary_index"} {
				v := gjson.GetBytes(raw, field)
				if v.Exists() {
					d.template[field] = v.Value()
					d.identity[field] = v.Raw
				}
			}
			f.channels[key] = d
		}
		if d != nil {
			text := stripOpenAIRecoveryDisplayNotices(d.pending + gjson.GetBytes(raw, "delta").String())
			keep := 0
			for _, notice := range openAIRecoveryDisplayNotices {
				for n := 1; n < len(notice) && n <= len(text); n++ {
					if n > keep && strings.HasSuffix(text, notice[:n]) {
						keep = n
					}
				}
			}
			d.pending = text[len(text)-keep:]
			if next, err := sjson.SetBytes(clean, "delta", text[:len(text)-keep]); err == nil {
				clean = next
			}
		}
	}
	// Extra deltas release an incomplete lookalike before done/terminal. Keep
	// sequence numbers monotonic without changing IDs or event order.
	seq := gjson.GetBytes(raw, "sequence_number")
	f.sequenced = seq.Type == gjson.Number && seq.Int() >= 0 && seq.Int() < 1<<52
	if f.sequenced {
		for i, payload := range before {
			if next, err := sjson.SetBytes(payload, "sequence_number", seq.Int()+f.offset+int64(i)); err == nil {
				before[i] = next
			}
		}
		if f.offset != 0 || len(before) != 0 {
			if next, err := sjson.SetBytes(clean, "sequence_number", seq.Int()+f.offset+int64(len(before))); err == nil {
				clean = next
			}
		}
		f.nextSequence = seq.Int() + f.offset + int64(len(before)) + 1
	}
	f.offset += int64(len(before))
	if terminal {
		f.channels = nil
		f.offset = 0
		f.sequenced = false
	}
	return append(before, clean)
}

// A separately written error header must reach the transport before its body.
// Release lookalikes before that header using the next downstream sequence, and
// retain the added offset for the terminal JSON that has not arrived yet.
func (f *openAIRecoveryDisplayFilter) flushBeforeErrorHeader() [][]byte {
	frames := f.flush(func(*openAIRecoveryDisplayDelta) bool { return true })
	for i, frame := range frames {
		if f.sequenced {
			if next, err := sjson.SetBytes(frame, "sequence_number", f.nextSequence); err == nil {
				frames[i] = next
			}
			f.nextSequence++
		}
	}
	f.offset += int64(len(frames))
	return frames
}

func (f *openAIRecoveryDisplayFilter) flush(match func(*openAIRecoveryDisplayDelta) bool) [][]byte {
	keys := make([]string, 0, len(f.channels))
	for key, d := range f.channels {
		if match(d) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var out [][]byte
	for _, key := range keys {
		d := f.channels[key]
		if d.pending != "" {
			d.template["delta"] = d.pending
			payload, _ := json.Marshal(d.template)
			out = append(out, payload)
		}
		delete(f.channels, key)
	}
	return out
}

// This writer sits AFTER semantic-output/replay decisions. Removing display
// notices cannot turn an already-sent generation into permission to retry.
type openAIRecoveryDisplayWriter struct {
	preserveLineWrites bool
	gin.ResponseWriter
	mu            sync.Mutex
	filter        openAIRecoveryDisplayFilter
	pending       []byte
	err           error
	bypass        bool
	errorEvent    bool
}

func (w *openAIRecoveryDisplayWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return 0, w.err
	}
	// The passthrough reader writes event-name lines separately. An error
	// header's physical Write can fail before its body reaches the capture
	// writer; buffering it would falsely promote unknown status to the body's
	// status. Retain those boundaries while still filtering the JSON data line.
	line := strings.TrimSuffix(strings.TrimSuffix(string(p), "\n"), "\r")
	eventName := strings.TrimSpace(strings.TrimPrefix(line, "event:"))
	errorHeader := strings.HasPrefix(line, "event:") && (eventName == "response.failed" || eventName == "response.incomplete" || eventName == "error")
	if len(w.pending) == 0 && errorHeader && bytes.HasSuffix(p, []byte("\n")) {
		for _, frame := range w.filter.flushBeforeErrorHeader() {
			w.writeRaw(append(append([]byte("data: "), frame...), '\n', '\n'))
		}
		w.errorEvent = true
		w.writeRaw(p)
		if w.err != nil {
			return 0, w.err
		}
		return len(p), nil
	}
	for _, b := range p {
		w.pending = append(w.pending, b)
		if len(w.pending) > 1<<20 {
			for _, frame := range w.filter.flush(func(*openAIRecoveryDisplayDelta) bool { return true }) {
				w.writeRaw(append(append([]byte("data: "), frame...), '\n', '\n'))
			}
			w.writeRaw(w.pending)
			w.pending = nil
			w.bypass = true
		}
		if b != '\n' {
			continue
		}
		if w.errorEvent {
			w.writeErrorLine(w.pending)
			if bytes.Equal(w.pending, []byte("\n")) || bytes.Equal(w.pending, []byte("\r\n")) {
				w.errorEvent = false
				w.bypass = false
			}
			w.pending = nil
		} else if bytes.HasSuffix(w.pending, []byte("\n\n")) || bytes.HasSuffix(w.pending, []byte("\r\n\r\n")) {
			w.writeEvent(w.pending)
			w.pending = nil
			w.bypass = false
		}
	}
	if w.err != nil {
		return 0, w.err
	}
	return len(p), nil
}

func (w *openAIRecoveryDisplayWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *openAIRecoveryDisplayWriter) writeErrorLine(line []byte) {
	if !w.bypass && bytes.HasPrefix(line, []byte("data:")) {
		value := bytes.TrimSpace(line[len("data:"):])
		kind := gjson.GetBytes(value, "type").String()
		if gjson.ValidBytes(value) && (kind == "response.failed" || kind == "response.incomplete" || kind == "error") {
			// The header already drained every channel, so this terminal produces
			// exactly one frame. Preserve the data prefix and its physical newline.
			frame := w.filter.process(value)[0]
			if !bytes.Equal(frame, value) {
				start := bytes.Index(line, value)
				clean := append([]byte(nil), line[:start]...)
				clean = append(clean, frame...)
				line = append(clean, line[start+len(value):]...)
			}
		}
	}
	w.writeRaw(line)
}

func (w *openAIRecoveryDisplayWriter) writeRaw(p []byte) {
	w.writeRawChunks(p, w.preserveLineWrites)
}

func (w *openAIRecoveryDisplayWriter) writeRawChunks(p []byte, splitLines bool) {
	// Passthrough emits each SSE line separately. Preserve the blank-line
	// write so a disconnect there cannot become a delivered/flushed event.
	for len(p) > 0 && w.err == nil {
		chunk := p
		if splitLines {
			if end := bytes.IndexByte(p, '\n'); end >= 0 {
				chunk = p[:end+1]
			}
		}
		n, err := w.ResponseWriter.Write(chunk)
		w.err = err
		if w.err == nil && n != len(chunk) {
			w.err = io.ErrShortWrite
		}
		p = p[len(chunk):]
	}
}

func (w *openAIRecoveryDisplayWriter) writeEvent(event []byte) {
	if w.bypass {
		w.writeRaw(event)
		return
	}
	var data, metadata []string
	unknown := false
	for _, line := range strings.Split(strings.ReplaceAll(string(event), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		} else if strings.HasPrefix(line, "id:") || strings.HasPrefix(line, "retry:") || strings.HasPrefix(line, ":") {
			metadata = append(metadata, line)
		} else if line != "" && !strings.HasPrefix(line, "event:") {
			unknown = true
		}
	}
	if len(data) == 0 {
		// Heartbeats arrive as one physical write, unlike scanned data lines.
		// Preserve that boundary and the existing keepalive byte accounting.
		w.writeRawChunks(event, false)
		return
	}
	value := []byte(strings.Join(data, "\n"))
	if string(value) == "[DONE]" {
		for _, frame := range w.filter.flush(func(*openAIRecoveryDisplayDelta) bool { return true }) {
			w.writeRaw(append(append([]byte("data: "), frame...), '\n', '\n'))
		}
		w.writeRaw(event)
		return
	}
	if unknown || !gjson.ValidBytes(value) {
		for _, frame := range w.filter.flush(func(*openAIRecoveryDisplayDelta) bool { return true }) {
			w.writeRaw(append(append([]byte("data: "), frame...), '\n', '\n'))
		}
		w.writeRaw(event)
		return
	}
	frames := w.filter.process(value)
	if len(frames) == 1 && bytes.Equal(frames[0], value) {
		w.writeRaw(event)
		return
	}
	for i, frame := range frames {
		if i == len(frames)-1 {
			for _, line := range metadata {
				w.writeRaw([]byte(line + "\n"))
			}
		}
		kind := gjson.GetBytes(frame, "type").String()
		if kind != "" && !strings.ContainsAny(kind, "\r\n") {
			w.writeRaw([]byte("event: " + kind + "\n"))
		}
		w.writeRaw(append(append([]byte("data: "), frame...), '\n', '\n'))
	}
}

func (w *openAIRecoveryDisplayWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	// The upstream reader owns flush timing, including its deliberate final
	// flush of a residual event at EOF/cancellation. Do not emit an empty
	// flush now and move those bytes to our deferred cleanup instead.
	if len(w.pending) > 0 && w.err == nil {
		if w.errorEvent {
			w.writeErrorLine(w.pending)
		} else {
			w.writeEvent(w.pending)
		}
		w.pending = nil
		w.bypass = false
	}
	return w.flushUnderlying()
}

func (w *openAIRecoveryDisplayWriter) flushUnderlying() error {
	if w.err != nil {
		return w.err
	}
	return FlushGatewayResponse(w.ResponseWriter)
}

func (w *openAIRecoveryDisplayWriter) Flush() { _ = w.FlushError() }

func (w *openAIRecoveryDisplayWriter) finish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	wrote := false
	for _, frame := range w.filter.flush(func(*openAIRecoveryDisplayDelta) bool { return true }) {
		w.writeRaw(append(append([]byte("data: "), frame...), '\n', '\n'))
		wrote = true
	}
	if len(w.pending) > 0 {
		w.writeRaw(w.pending)
		w.pending = nil
		wrote = true
	}
	if wrote {
		_ = w.flushUnderlying()
	}
}
