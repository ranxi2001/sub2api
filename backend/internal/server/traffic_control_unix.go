//go:build !windows

package server

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

// WatchTrafficControl reloads a persistent, local maintenance marker. Signals
// merely request a reload: an untrusted request cannot choose a file or action.
// The independent controller writes the marker before signalling the main PID.
func (l *Lifecycle) WatchTrafficControl(ctx context.Context, dataDir string) {
	path := filepath.Join(dataDir, "lb-maintenance")
	reload := func() {
		_, err := os.Stat(path)
		l.SetMaintenance(err == nil || !os.IsNotExist(err))
	}
	reload()
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		defer signal.Stop(ch)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ch:
				reload()
			}
		}
	}()
}
