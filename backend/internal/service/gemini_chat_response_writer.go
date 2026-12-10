package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/googleapi"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"net/http"
	"strings"
)

type GeminiChatResponseWriter struct {
	conversionErr error
	gin.ResponseWriter
	model      string
	status     int
	buf        bytes.Buffer
	sawWrite   bool
	streaming  bool
	committed  bool
	finished   bool
	translator *apicompat.GeminiSSETranslator
}

func NewGeminiChatResponseWriter(base gin.ResponseWriter, model string) *GeminiChatResponseWriter {
	return &GeminiChatResponseWriter{
		ResponseWriter: base,
		model:          model,
		translator:     apicompat.NewGeminiSSETranslator(model),
	}
}

func (w *GeminiChatResponseWriter) Status() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (w *GeminiChatResponseWriter) Size() int {
	if w.streaming {
		return w.ResponseWriter.Size()
	}
	if w.buf.Len() > 0 {
		return w.buf.Len()
	}
	return w.ResponseWriter.Size()
}

func (w *GeminiChatResponseWriter) Written() bool {
	return w.sawWrite || w.committed || w.ResponseWriter.Written()
}

func (w *GeminiChatResponseWriter) WriteHeader(code int) {
	if code > 0 {
		w.status = code
	}
}

func (w *GeminiChatResponseWriter) WriteHeaderNow() {
	if w.streaming {
		w.commitStreamHeader()
	}
}

func (w *GeminiChatResponseWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *GeminiChatResponseWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !w.streaming && strings.Contains(strings.ToLower(w.Header().Get("Content-Type")), "text/event-stream") {
		w.streaming = true
	}
	if w.streaming {
		w.commitStreamHeader()
		converted := w.translator.Push(p)
		if len(converted) == 0 {
			w.sawWrite = true
			return len(p), nil
		}
		_, err := w.ResponseWriter.Write(converted)
		w.sawWrite = true
		if err != nil {
			return 0, err
		}
		if bytes.HasPrefix(converted, []byte(":")) || bytes.Contains(converted, []byte("\n:")) {
			w.ResponseWriter.Flush()
		}
		return len(p), nil
	}
	_, _ = w.buf.Write(p)
	w.sawWrite = true
	return len(p), nil
}

func (w *GeminiChatResponseWriter) Flush() {
	if w.streaming && w.committed {
		w.ResponseWriter.Flush()
	}
}

func (w *GeminiChatResponseWriter) commitStreamHeader() {
	if w.committed {
		return
	}
	w.committed = true
	w.Header().Del("Content-Length")
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/event-stream")
	}
	w.ResponseWriter.WriteHeader(w.Status())
}

func (w *GeminiChatResponseWriter) Finish() {
	if w == nil || w.finished {
		return
	}
	w.finished = true
	if w.streaming {
		if extra := w.translator.Flush(); len(extra) > 0 {
			w.commitStreamHeader()
			_, _ = w.ResponseWriter.Write(extra)
		}
		if w.committed {
			w.ResponseWriter.Flush()
		}
		return
	}
	if !w.sawWrite {
		if w.status != 0 {
			w.ResponseWriter.WriteHeader(w.status)
		}
		return
	}
	status := w.Status()
	body := w.buf.Bytes()
	header := w.Header()
	header.Del("Content-Length")
	out, status := geminiBodyFromChatResponse(status, body, w.model)
	if status >= 400 && w.Status() < 400 {
		w.conversionErr = errors.New("gemini upstream response conversion failed")
	}
	header.Set("Content-Type", "application/json; charset=utf-8")
	w.ResponseWriter.WriteHeader(status)
	_, _ = w.ResponseWriter.Write(out)
}

func geminiBodyFromChatResponse(status int, body []byte, model string) ([]byte, int) {
	if status >= 400 || gjson.GetBytes(body, "error").Exists() && !gjson.GetBytes(body, "choices").Exists() {
		if status < 400 {
			status = http.StatusBadGateway
		}
		return googleErrorBody(status, openAIErrorMessage(body)), status
	}
	converted, err := apicompat.ChatCompletionsJSONToGemini(body, model)
	if err != nil {
		return googleErrorBody(http.StatusBadGateway, "Failed to convert upstream response"), http.StatusBadGateway
	}
	return converted, status
}

func openAIErrorMessage(body []byte) string {
	message := strings.TrimSpace(gjson.GetBytes(body, "error.message").String())
	if message == "" {
		message = strings.TrimSpace(gjson.GetBytes(body, "message").String())
	}
	if message == "" {
		message = strings.TrimSpace(string(body))
	}
	if message == "" {
		return "Upstream request failed"
	}
	return message
}

func googleErrorBody(status int, message string) []byte {
	if status < 400 {
		status = http.StatusBadGateway
	}
	encoded, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"code":    status,
			"message": message,
			"status":  googleapi.HTTPStatusToGoogleStatus(status),
		},
	})
	if err != nil {
		return []byte(`{"error":{"code":502,"message":"Upstream request failed","status":"INTERNAL"}}`)
	}
	return encoded
}

func (w *GeminiChatResponseWriter) Err() error { return w.conversionErr }
