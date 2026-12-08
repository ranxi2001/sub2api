package service

import "context"

// Explicit source probes remain isolated from ordinary account-health accounting.
type astraSourceAcquisitionKey struct{}

func WithAstraSourceAcquisition(ctx context.Context) context.Context {
	return context.WithValue(ctx, astraSourceAcquisitionKey{}, true)
}
func IsAstraSourceAcquisition(ctx context.Context) bool {
	v, _ := ctx.Value(astraSourceAcquisitionKey{}).(bool)
	return v
}
