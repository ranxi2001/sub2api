package handler

import (
	"bytes"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Account mode is not known while waiting for user capacity. Delay only local
// admission output until selection: compatibility keeps it, passthrough drops
// its keepalives. This writer is removed before any upstream POST/response.
type messagesAdmissionPrelude struct {
	gin.ResponseWriter
	header       http.Header
	body         bytes.Buffer
	status, size int
	flush        bool
}

func newMessagesAdmissionPrelude(w gin.ResponseWriter) *messagesAdmissionPrelude {
	return &messagesAdmissionPrelude{ResponseWriter: w, header: w.Header().Clone(), status: http.StatusOK, size: -1}
}

func (w *messagesAdmissionPrelude) Header() http.Header { return w.header }
func (w *messagesAdmissionPrelude) Status() int         { return w.status }
func (w *messagesAdmissionPrelude) Size() int           { return w.size }
func (w *messagesAdmissionPrelude) Written() bool       { return w.size >= 0 }
func (w *messagesAdmissionPrelude) WriteHeader(status int) {
	if !w.Written() {
		w.status = status
	}
}
func (w *messagesAdmissionPrelude) WriteHeaderNow() {
	if w.size < 0 {
		w.size = 0
	}
}
func (w *messagesAdmissionPrelude) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *messagesAdmissionPrelude) Write(p []byte) (int, error) {
	if w.body.Len()+len(p) > 64*1024 {
		return 0, io.ErrShortBuffer
	}
	w.WriteHeaderNow()
	n, err := w.body.Write(p)
	w.size += n
	return n, err
}
func (w *messagesAdmissionPrelude) Flush()            { w.WriteHeaderNow(); w.flush = true }
func (w *messagesAdmissionPrelude) FlushError() error { w.Flush(); return nil }

func (w *messagesAdmissionPrelude) commit() error {
	clear(w.ResponseWriter.Header())
	for key, values := range w.header {
		w.ResponseWriter.Header()[key] = values
	}
	if !w.Written() {
		return nil
	}
	w.ResponseWriter.WriteHeader(w.status)
	w.ResponseWriter.WriteHeaderNow()
	if _, err := w.ResponseWriter.Write(w.body.Bytes()); err != nil {
		return err
	}
	if w.flush {
		return service.FlushGatewayResponse(w.ResponseWriter)
	}
	return nil
}
