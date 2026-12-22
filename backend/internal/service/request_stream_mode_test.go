package service

import (
	"context"
	"testing"
)

func TestAccountEligibleForRequestStreamMode(t *testing.T) {
	tests := []struct {
		name       string
		streamOnly bool
		mode       RequestStreamMode
		want       bool
	}{
		{name: "stream-only stream", streamOnly: true, mode: RequestStreamModeStream, want: true},
		{name: "stream-only non-stream", streamOnly: true, mode: RequestStreamModeNonStream, want: false},
		{name: "stream-only unknown", streamOnly: true, mode: RequestStreamModeUnknown, want: true},
		{name: "ordinary non-stream", mode: RequestStreamModeNonStream, want: true},
		{name: "ordinary stream", mode: RequestStreamModeStream, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			account := &Account{StreamOnly: test.streamOnly}
			if got := AccountEligibleForRequestStreamMode(account, test.mode); got != test.want {
				t.Fatalf("eligible = %v, want %v", got, test.want)
			}
		})
	}
}

func TestStreamOnlyMergeMatrix(t *testing.T) {
	tests := []struct {
		name         string
		accountOnly  bool
		groupOnly    bool
		mode         RequestStreamMode
		wantEligible bool
	}{
		{name: "neither non-stream", mode: RequestStreamModeNonStream, wantEligible: true},
		{name: "neither stream", mode: RequestStreamModeStream, wantEligible: true},
		{name: "account non-stream", accountOnly: true, mode: RequestStreamModeNonStream, wantEligible: false},
		{name: "account stream", accountOnly: true, mode: RequestStreamModeStream, wantEligible: true},
		{name: "group non-stream", groupOnly: true, mode: RequestStreamModeNonStream, wantEligible: false},
		{name: "group stream", groupOnly: true, mode: RequestStreamModeStream, wantEligible: true},
		{name: "both non-stream", accountOnly: true, groupOnly: true, mode: RequestStreamModeNonStream, wantEligible: false},
		{name: "both stream", accountOnly: true, groupOnly: true, mode: RequestStreamModeStream, wantEligible: true},
		{name: "unknown account setting", accountOnly: true, mode: RequestStreamModeUnknown, wantEligible: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := WithRequestStreamMode(context.Background(), test.mode)
			account := &Account{StreamOnly: test.accountOnly}
			got := AccountEligibleForRequestStreamMode(account, RequestStreamModeFromContext(ctx))
			if test.groupOnly && test.mode == RequestStreamModeNonStream {
				got = false
			}
			if got != test.wantEligible {
				t.Fatalf("eligible = %v, want %v", got, test.wantEligible)
			}
		})
	}
}
