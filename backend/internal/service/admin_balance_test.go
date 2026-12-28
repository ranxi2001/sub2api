//go:build unit

package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestAdminBalanceRetry(t *testing.T) {
	for _, tc := range []struct {
		code     pq.ErrorCode
		attempts int
	}{{"55P03", 2}, {"40P01", 2}, {"23505", 1}, {"57014", 1}} {
		t.Run(string(tc.code), func(t *testing.T) {
			calls := 0
			_, err := retryAdminBalance(context.Background(), func() (*RedeemCode, error) {
				calls++
				if calls == 1 {
					return nil, fmt.Errorf("wrapped: %w", &pq.Error{Code: tc.code})
				}
				return &RedeemCode{}, nil
			})
			require.Equal(t, tc.attempts, calls)
			require.Equal(t, tc.attempts == 1, err != nil)
		})
	}
	t.Run("cancellation stops backoff", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		calls := 0
		_, err := retryAdminBalance(ctx, func() (*RedeemCode, error) { calls++; cancel(); return nil, &pq.Error{Code: "55P03"} })
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, 1, calls)
	})
	t.Run("business error", func(t *testing.T) {
		calls := 0
		_, err := retryAdminBalance(context.Background(), func() (*RedeemCode, error) { calls++; return nil, ErrBalanceNegative })
		require.ErrorIs(t, err, ErrBalanceNegative)
		require.Equal(t, 1, calls)
	})
}
