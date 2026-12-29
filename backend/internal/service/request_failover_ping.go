package service

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// Proxies in front of the gateway commonly close a connection after 60-100
	// silent seconds, which a high-effort request can exceed.
	failoverPingAfter    = 15 * time.Second
	failoverPingInterval = 10 * time.Second
)

// failoverPinger keeps the customer's connection open while a silent upstream
// stream is held back. Pings are counted as keepalive bytes, so a request that
// received nothing else can still move to another account.
type failoverPinger struct {
	c        *gin.Context
	frame    string
	after    time.Duration
	interval time.Duration
	started  time.Time
}

func newFailoverPinger(c *gin.Context, frame string) *failoverPinger {
	return &failoverPinger{c: c, frame: frame, after: failoverPingAfter, interval: failoverPingInterval, started: time.Now()}
}

// start pings until the returned function is called. That function waits for a
// ping in progress, so the caller can write to the response again.
func (p *failoverPinger) start() (stop func()) {
	if p == nil {
		return func() {}
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		// A timer with a past deadline fires at once.
		timer := time.NewTimer(p.after - time.Since(p.started))
		defer timer.Stop()
		for {
			select {
			case <-done:
				return
			case <-p.c.Request.Context().Done():
				return
			case <-timer.C:
			}
			if !p.ping() {
				return
			}
			timer.Reset(p.interval)
		}
	})
	return func() {
		close(done)
		wg.Wait()
	}
}

func (p *failoverPinger) ping() bool {
	if !APIKeyGroupFailoverFromContext(p.c.Request.Context()).BeginHeartbeat() {
		return true
	}
	if !p.c.Writer.Written() {
		header := p.c.Writer.Header()
		header.Set("Content-Type", "text/event-stream")
		header.Set("Cache-Control", "no-cache")
		header.Set("Connection", "keep-alive")
		header.Set("X-Accel-Buffering", "no")
		p.c.Status(http.StatusOK)
	}
	n, err := p.c.Writer.WriteString(p.frame)
	recordOpenAIStreamKeepaliveBytes(p.c, n)
	if err != nil {
		return false
	}
	p.c.Writer.Flush()
	return true
}
