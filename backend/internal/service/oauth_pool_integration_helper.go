//go:build integration

package service

import "context"

// EvaluateOAuthPoolForTesting drives the production observer, planner and durable
// executor synchronously. It makes no provider requests and exists only in
// integration builds, including the identical oracle on the unfixed baseline.
func (s *AccountOpsService) EvaluateOAuthPoolForTesting(ctx context.Context, cfg OAuthAutoConfig) {
	s.evaluateOAuthPool(ctx, cfg)
}
