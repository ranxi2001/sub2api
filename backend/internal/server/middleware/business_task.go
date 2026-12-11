package middleware

import "context"

type businessTaskKey struct{}

// WithBusinessTaskRetainer lets an admitted request retain its lifecycle while
// accepted work finishes outside the HTTP handler. It does not detach contexts.
func WithBusinessTaskRetainer(ctx context.Context, retain func() func()) context.Context {
	return context.WithValue(ctx, businessTaskKey{}, retain)
}

// RetainBusinessTask must be called before the admitted handler returns. The
// caller releases the lease only after execution and result persistence finish.
func RetainBusinessTask(ctx context.Context) func() {
	if retain, ok := ctx.Value(businessTaskKey{}).(func() func()); ok {
		return retain()
	}
	return func() {}
}
