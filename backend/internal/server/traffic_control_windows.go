//go:build windows

package server

import "context"

func (l *Lifecycle) WatchTrafficControl(context.Context, string) {}
