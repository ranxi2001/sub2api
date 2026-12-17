// Package sysutil provides system-level utilities for process management.
package sysutil

import (
	"log"
	"runtime"
)

var restartRequests = make(chan struct{}, 1)

// RestartRequests lets the process owner drain HTTP requests and billing
// workers before returning from main. The supervisor then restarts it.
func RestartRequests() <-chan struct{} { return restartRequests }

// RestartService coalesces repeated requests without terminating the caller.
func RestartService() error {
	if runtime.GOOS != "linux" {
		log.Println("Service restart via exit only works on Linux with systemd")
		return nil
	}

	select {
	case restartRequests <- struct{}{}:
		log.Println("Service restart requested, draining active requests")
	default:
	}
	return nil
}

// RestartServiceAsync is a fire-and-forget version of RestartService.
// It logs errors instead of returning them, suitable for goroutine usage.
func RestartServiceAsync() {
	if err := RestartService(); err != nil {
		log.Printf("Service restart failed: %v", err)
		log.Println("Please restart the service manually: sudo systemctl restart sub2api")
	}
}
