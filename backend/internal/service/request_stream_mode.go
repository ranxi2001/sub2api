package service

import "context"

type RequestStreamMode uint8

const (
	RequestStreamModeUnknown RequestStreamMode = iota
	RequestStreamModeStream
	RequestStreamModeNonStream
)

type requestStreamModeContextKey struct{}

func WithRequestStreamMode(ctx context.Context, mode RequestStreamMode) context.Context {
	return context.WithValue(ctx, requestStreamModeContextKey{}, mode)
}

func RequestStreamModeFromContext(ctx context.Context) RequestStreamMode {
	mode, _ := ctx.Value(requestStreamModeContextKey{}).(RequestStreamMode)
	return mode
}

func AccountEligibleForRequestStreamMode(account *Account, mode RequestStreamMode) bool {
	return account != nil && (mode != RequestStreamModeNonStream || !account.StreamOnly)
}
