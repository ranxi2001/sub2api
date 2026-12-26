//go:build linux || darwin || freebsd || netbsd || openbsd

package graceful

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestForwardTrafficSignal(t *testing.T) {
	var received []os.Signal
	active := &managedWorker{sendSignal: func(sig os.Signal) error {
		received = append(received, sig)
		return nil
	}}

	require.True(t, forwardTrafficSignal(syscall.SIGUSR1, active))
	require.True(t, forwardTrafficSignal(syscall.SIGUSR2, active))
	require.False(t, forwardTrafficSignal(syscall.SIGTERM, active))
	require.False(t, forwardTrafficSignal(syscall.SIGINT, active))
	require.False(t, forwardTrafficSignal(syscall.SIGHUP, active))
	require.Equal(t, []os.Signal{syscall.SIGUSR1, syscall.SIGUSR2}, received)
}

func TestForwardTrafficSignalWithoutLiveWorker(t *testing.T) {
	exited := &managedWorker{sendSignal: func(os.Signal) error { return os.ErrProcessDone }}
	for _, sig := range []os.Signal{syscall.SIGUSR1, syscall.SIGUSR2} {
		require.True(t, forwardTrafficSignal(sig, nil))
		require.True(t, forwardTrafficSignal(sig, exited))
	}
}
