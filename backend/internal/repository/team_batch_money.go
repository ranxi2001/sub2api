package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func applyTeamBatchImageMoney(ctx context.Context, tx *sql.Tx, c *service.BatchImageBalanceHoldCommand, operation string) (*service.BatchImageBalanceHoldResult, error) {
	want := map[string]string{"hold": service.BatchImageHoldRequestID(c.BatchID), "capture": service.BatchImageCaptureRequestID(c.BatchID), "release": service.BatchImageReleaseRequestID(c.BatchID)}[operation]
	if c.BatchID == "" || c.RequestID != want {
		return nil, service.ErrUsageBillingRequestConflict
	}
	team := *c.TeamID
	var balance, frozen float64
	if err := tx.QueryRowContext(ctx, "SELECT balance,frozen_balance FROM teams WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", team).Scan(&balance, &frozen); err != nil {
		return nil, err
	}
	var owner int64
	var held float64
	var state string
	var savedTeam *int64
	err := tx.QueryRowContext(ctx, "SELECT user_id,hold_amount,state,team_id FROM batch_image_money_holds WHERE batch_id=$1 AND api_key_id=$2 FOR UPDATE", c.BatchID, c.APIKeyID).Scan(&owner, &held, &state, &savedTeam)
	if errors.Is(err, sql.ErrNoRows) {
		if operation == "hold" {
			if err = checkTeamReservation(ctx, tx, team, c.UserID, c.APIKeyID, "", c.HoldAmount, ""); err != nil {
				// Batch and video clients use a single insufficient-funds result.
				if errors.Is(err, service.ErrAPIKeyQuotaExhausted) {
					return nil, service.ErrTeamInsufficientBalance
				}
				return nil, err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE teams SET balance=balance-$2,frozen_balance=frozen_balance+$2,updated_at=now() WHERE id=$1", team, c.HoldAmount); err != nil {
				return nil, err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO batch_image_money_holds(batch_id,api_key_id,user_id,team_id,hold_amount,state) VALUES($1,$2,$3,$4,$5,'held')`, c.BatchID, c.APIKeyID, c.UserID, team, c.HoldAmount)
			balance -= c.HoldAmount
			frozen += c.HoldAmount
		} else if operation == "release" || operation == "capture" && c.HoldAmount == 0 && c.ActualAmount == 0 {
			next := "released"
			if operation == "capture" {
				next = "captured"
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO batch_image_money_holds(batch_id,api_key_id,user_id,team_id,hold_amount,actual_amount,state) VALUES($1,$2,$3,$4,0,0,$5)`, c.BatchID, c.APIKeyID, c.UserID, team, next)
		} else {
			return nil, service.ErrUsageBillingRequestConflict
		}
	} else if err == nil {
		if savedTeam == nil || *savedTeam != team || owner != c.UserID || held != c.HoldAmount || state != "held" || operation == "hold" {
			return nil, service.ErrUsageBillingRequestConflict
		}
		if frozen < held || c.ActualAmount > held {
			return nil, service.ErrBatchImageSettlementCostExceedsHold
		}
		actual := 0.0
		next := "released"
		if operation == "capture" {
			actual = c.ActualAmount
			next = "captured"
		}
		if _, err = tx.ExecContext(ctx, "UPDATE teams SET balance=balance+$2,frozen_balance=frozen_balance-$3,updated_at=now() WHERE id=$1", team, held-actual, held); err != nil {
			return nil, err
		}
		if operation == "capture" {
			billing := &service.UsageBillingCommand{TeamID: c.TeamID, APIKeyID: c.APIKeyID, UserID: c.UserID, BalanceCost: actual, PlatformUsageAt: time.Now().UTC()}
			// The money was removed by the hold; restore the captured amount before the
			// common atomic counters/debit so there is one net debit and one rollup.
			if _, err = tx.ExecContext(ctx, "UPDATE teams SET balance=balance+$2 WHERE id=$1", team, actual); err != nil {
				return nil, err
			}
			if err = applyTeamBilling(ctx, tx, billing, &service.UsageBillingApplyResult{}); err != nil {
				return nil, err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE batch_image_money_holds SET state=$3,actual_amount=$4 WHERE batch_id=$1 AND api_key_id=$2", c.BatchID, c.APIKeyID, next, actual)
		balance += held - actual
		frozen -= held
	}
	if err != nil {
		return nil, err
	}
	return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, nil
}
