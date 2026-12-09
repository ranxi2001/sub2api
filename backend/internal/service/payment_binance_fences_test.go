//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"entgo.io/ent"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

// These are real PostgreSQL interleavings. Hooks stop the winner after its
// checks, before its write; pg_locks establishes that the other transaction is
// waiting. No timing delay is used to decide who won.
func TestBinancePostgresInstanceMutationFences(t *testing.T) {
	for _, winner := range []string{"admin", "create"} {
		for _, operation := range []string{"update", "delete"} {
			t.Run(winner+"_"+operation, func(t *testing.T) {
				s, db := binancePostgresTestService(t)
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				config := &PaymentConfigService{entClient: s.entClient}
				instance, err := s.entClient.PaymentProviderInstance.UpdateOneID(1).SetConfig(`{"apiKey":"fixture-api","secretKey":"fixture-secret","receiverId":"123","currency":"CNY"}`).Save(ctx)
				require.NoError(t, err)
				var selectedConfig map[string]string
				require.NoError(t, json.Unmarshal([]byte(instance.Config), &selectedConfig))
				selection := &payment.InstanceSelection{InstanceID: "1", ProviderKey: payment.TypeBinancePay, Config: selectedConfig, SupportedTypes: instance.SupportedTypes}
				user, err := s.entClient.User.Create().SetEmail("fence@example.invalid").SetPasswordHash("fixture").Save(ctx)
				require.NoError(t, err)
				entered, release := make(chan struct{}), make(chan struct{})
				defer func() {
					select {
					case <-release:
					default:
						close(release)
					}
				}()
				pause := func(next dbent.Mutator) dbent.Mutator {
					return dbent.MutateFunc(func(ctx context.Context, mutation dbent.Mutation) (dbent.Value, error) {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
						return next.Mutate(ctx, mutation)
					})
				}
				if winner == "admin" {
					s.entClient.PaymentProviderInstance.Use(pause)
				} else {
					// Only pause the first Create, not the recharge-code update.
					s.entClient.PaymentOrder.Use(func(next dbent.Mutator) dbent.Mutator {
						paused := pause(next)
						return dbent.MutateFunc(func(ctx context.Context, m dbent.Mutation) (dbent.Value, error) {
							if m.Op().Is(ent.OpCreate) {
								return paused.Mutate(ctx, m)
							}
							return next.Mutate(ctx, m)
						})
					})
				}
				type outcome struct {
					order *dbent.PaymentOrder
					err   error
				}
				created := make(chan outcome, 1)
				mutated := make(chan error, 1)
				create := func() {
					o, err := s.createOrderInTx(ctx, CreateOrderRequest{UserID: user.ID, PaymentType: payment.TypeBinancePay, OrderType: payment.OrderTypeBalance, binanceQuote: &BinancePaymentQuote{BaseAmount: "10.00", Rate: "6.6"}}, &User{ID: user.ID, Email: user.Email}, nil, &PaymentConfig{MaxPendingOrders: 64}, 10, 66, 0, 66, 0, selection)
					created <- outcome{o, err}
				}
				mutate := func() {
					if operation == "delete" {
						mutated <- config.DeleteProviderInstance(ctx, 1)
						return
					}
					_, err := config.UpdateProviderInstance(ctx, 1, UpdateProviderInstanceRequest{Config: map[string]string{"receiverId": "456"}})
					mutated <- err
				}
				if winner == "admin" {
					go mutate()
				} else {
					go create()
				}
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if winner == "admin" {
					go create()
				} else {
					go mutate()
				}
				// On the unfenced source the loser can finish before the winner.
				var earlyCreate *outcome
				var earlyMutation *error
				ticker := time.NewTicker(5 * time.Millisecond)
				defer ticker.Stop()
			waitForLoser:
				for {
					select {
					case result := <-created:
						earlyCreate = &result
						break waitForLoser
					case err := <-mutated:
						earlyMutation = &err
						break waitForLoser
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-ticker.C:
						var waiting bool
						err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid WHERE l.locktype='advisory' AND NOT l.granted AND a.datname=current_database() AND l.classid=((hashtextextended('binance-instance:1',0) >> 32) & 4294967295)::oid AND l.objid=(hashtextextended('binance-instance:1',0) & 4294967295)::oid AND a.application_name=current_schema())`).Scan(&waiting)
						require.NoError(t, err)
						if waiting {
							break waitForLoser
						}
					}
				}
				close(release)
				var result outcome
				if earlyCreate != nil {
					result = *earlyCreate
				} else {
					select {
					case result = <-created:
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
				var mutationErr error
				if earlyMutation != nil {
					mutationErr = *earlyMutation
				} else {
					select {
					case mutationErr = <-mutated:
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
				if winner == "admin" {
					require.NoError(t, mutationErr)
					require.Nil(t, result.order)
					require.Equal(t, "BINANCE_INSTANCE_CHANGED", infraerrors.Reason(result.err))
					count, err := s.entClient.PaymentOrder.Query().Count(ctx)
					require.NoError(t, err)
					require.Zero(t, count, "stale selection must not create payment instructions")
					var allocations int
					require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM binance_payment_allocations").Scan(&allocations))
					require.Zero(t, allocations)
				} else {
					require.NoError(t, result.err)
					require.Equal(t, "123", PaymentOrderBinanceDetails(result.order).ReceiverID)
					require.Equal(t, "PENDING_ORDERS", infraerrors.Reason(mutationErr))
					name := "safe name edit"
					_, err := config.UpdateProviderInstance(ctx, 1, UpdateProviderInstanceRequest{Name: &name})
					require.NoError(t, err, "pending identity protection must permit a name edit")
					saved, err := s.entClient.PaymentProviderInstance.Get(ctx, 1)
					require.NoError(t, err)
					require.JSONEq(t, instance.Config, saved.Config)
					// The same protection continues after cancellation or expiry.
					for _, status := range []string{OrderStatusCancelled, OrderStatusExpired} {
						_, err := s.entClient.PaymentOrder.UpdateOneID(result.order.ID).SetStatus(status).Save(ctx)
						require.NoError(t, err)
						go mutate()
						require.Equal(t, "PENDING_ORDERS", infraerrors.Reason(<-mutated), fmt.Sprint(status))
					}
				}
			})
		}
	}
}
