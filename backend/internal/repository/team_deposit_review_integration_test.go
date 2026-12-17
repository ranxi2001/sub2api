//go:build integration

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func seedTransferReview(t *testing.T, db *sql.DB, user int64, n int) int64 {
	t.Helper()
	var admin int64
	require.NoError(t, db.QueryRowContext(t.Context(), `INSERT INTO users(email,password_hash,role)
        VALUES($1,'test-only','admin') RETURNING id`, uuid.NewString()+"@example.com").Scan(&admin))
	_, err := db.ExecContext(t.Context(), `INSERT INTO personal_transfer_leases(id,user_id,created_at)
        SELECT 'historical-'||n,$1,applied_at-n*interval '1 minute'
        FROM schema_migrations CROSS JOIN generate_series(1,$2::int) n
        WHERE filename='429_team_deposit_reservations.sql'`, user, n)
	require.NoError(t, err)
	return admin
}

func selectedReview(p *service.PersonalTransferReview) service.PersonalTransferReviewChange {
	c := service.PersonalTransferReviewChange{Action: "approve", Snapshot: p.Snapshot, Confirmed: true, Reason: "Verified against the synthetic request ledger"}
	for _, item := range p.Candidates {
		c.IDs = append(c.IDs, item.ID)
	}
	return c
}

func TestTeamWorkspaceHistoricDepositReview(t *testing.T) {
	ctx := t.Context()
	db, team, user, _ := teamBillingFixture(t)
	r := &teamRepository{db: db}
	admin := seedTransferReview(t, db, user, 26)
	_, err := db.ExecContext(ctx, `INSERT INTO personal_transfer_leases(id,user_id,funding_state)
       SELECT 'live-'||n,$1,'active' FROM generate_series(1,8) n`, user)
	require.NoError(t, err)
	preview := func(review, waiting int64) {
		t.Helper()
		p, err := r.PreviewTeamDeposit(ctx, team, user)
		require.NoError(t, err)
		require.Equal(t, review, p.Review)
		require.Equal(t, review, p.LegacyReview)
		require.Equal(t, waiting, p.Waiting)
		if review > 0 || waiting > 0 {
			require.Zero(t, p.Available)
		}
		if review > 0 {
			require.Zero(t, p.WaitingLimit)
		}
		if review == 0 && waiting > 0 {
			require.Equal(t, 100.0, p.WaitingLimit)
		}
	}
	deposit := func() error {
		_, err := r.DepositToTeamAtomic(ctx, team, user, decimal.NewFromInt(10), uuid.NewString(), "")
		return err
	}
	review := func() *service.PersonalTransferReview {
		t.Helper()
		p, err := r.PersonalTransferReview(ctx, admin, user)
		require.NoError(t, err)
		return p
	}
	preview(26, 8)
	require.ErrorIs(t, deposit(), service.ErrTeamUnsettledPersonalBilling)
	_, err = r.PersonalTransferReview(ctx, user, user)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	p := review()
	require.EqualValues(t, 8, p.Waiting)
	require.EqualValues(t, 26, p.Legacy)
	require.Len(t, p.Candidates, 26)
	require.Empty(t, p.History)
	c := selectedReview(p)
	_, err = r.ChangePersonalTransferReview(ctx, user, user, c)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	_, err = r.ChangePersonalTransferReview(ctx, admin, admin, c)
	require.ErrorIs(t, err, service.ErrPersonalTransferReviewChanged)
	bad := c
	bad.IDs = []string{c.IDs[0], "live-1"}
	_, err = r.ChangePersonalTransferReview(ctx, admin, user, bad)
	require.ErrorIs(t, err, service.ErrPersonalTransferReviewChanged)
	require.Empty(t, review().History)
	// A replay and two tabs racing each other may only create one decision.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { _, errs[i] = r.ChangePersonalTransferReview(ctx, admin, user, c) })
	}
	wg.Wait()
	if errs[0] != nil {
		errs[0], errs[1] = errs[1], errs[0]
	}
	require.NoError(t, errs[0])
	require.ErrorIs(t, errs[1], service.ErrPersonalTransferReviewChanged)
	p = review()
	require.Empty(t, p.Candidates)
	require.Len(t, p.History, 1)
	require.EqualValues(t, 26, p.History[0].Count)
	preview(0, 8)
	require.ErrorIs(t, deposit(), service.ErrTeamUnsettledPersonalBilling)
	undo := service.PersonalTransferReviewChange{Action: "revoke", BatchID: p.History[0].BatchID, Confirmed: true, Reason: "Test revocation"}
	_, err = r.ChangePersonalTransferReview(ctx, admin, admin, undo)
	require.ErrorIs(t, err, service.ErrPersonalTransferReviewChanged)
	_, err = r.ChangePersonalTransferReview(ctx, admin, user, undo)
	require.NoError(t, err)
	preview(26, 8)
	_, err = r.ChangePersonalTransferReview(ctx, admin, user, c)
	require.ErrorIs(t, err, service.ErrPersonalTransferReviewChanged)
	p = review()
	require.NotNil(t, p.History[0].RevokedBy)
	require.NotEqual(t, c.Snapshot, p.Snapshot)
	c = selectedReview(p)
	c.IDs = c.IDs[:24]
	_, err = r.ChangePersonalTransferReview(ctx, admin, user, c)
	require.NoError(t, err)
	preview(2, 8)
	_, err = r.ChangePersonalTransferReview(ctx, admin, user, selectedReview(review()))
	require.NoError(t, err)
	var personal, wallet decimal.Decimal
	var legacy int
	check := func(wantPersonal, wantWallet int64) {
		t.Helper()
		require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,(SELECT balance FROM teams WHERE id=$2),
            (SELECT count(*) FROM personal_transfer_leases WHERE user_id=$1 AND funding_state='legacy') FROM users WHERE id=$1`, user, team).Scan(&personal, &wallet, &legacy))
		require.True(t, personal.Equal(decimal.NewFromInt(wantPersonal)))
		require.True(t, wallet.Equal(decimal.NewFromInt(wantWallet)))
		require.Equal(t, 26, legacy)
	}
	check(100, 20)
	for i := 1; i <= 8; i++ {
		require.NoError(t, r.EndPersonalTransferLease(ctx, fmt.Sprintf("live-%d", i)))
	}
	preview(0, 0)
	require.NoError(t, deposit())
	check(90, 30)
	// A late event always overrides historical clearance. Never treat an
	// unresolved, blocked or merely queued receipt as proof of settlement.
	_, err = db.ExecContext(ctx, `INSERT INTO usage_billing_events(request_id,api_key_id,request_fingerprint,schema_version,payload,observed_at,state)
        VALUES('late',1,'fingerprint',1,'{"command":{"funding_lease_id":"historical-1"}}',now(),'blocked')`)
	require.NoError(t, err)
	preview(1, 0)
	require.Empty(t, review().Candidates)
	require.ErrorIs(t, deposit(), service.ErrTeamUnsettledPersonalBilling)
	check(90, 30)
}

func TestTeamWorkspaceHistoricDepositBoundaries(t *testing.T) {
	ctx := t.Context()
	db, _, user, _ := teamBillingFixture(t)
	r := &teamRepository{db: db}
	admin := seedTransferReview(t, db, user, 2)
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, q, args...)
		require.NoError(t, err)
	}
	read := func() *service.PersonalTransferReview {
		t.Helper()
		p, err := r.PersonalTransferReview(ctx, admin, user)
		require.NoError(t, err)
		return p
	}
	exec(`INSERT INTO personal_transfer_leases(id,user_id,created_at,funding_state,reserved_amount) VALUES
          ('mixed-version',$1,now(),'legacy',NULL),('aged',$1,now()-interval '2 days','active',NULL),
          ('manual',$1,now()-interval '3 days','review',NULL),('reserved',$1,now(),'bounded',2)`, user)
	p := read()
	require.EqualValues(t, 5, p.Review)
	require.EqualValues(t, 3, p.Legacy)
	require.Len(t, p.Candidates, 2)
	old := selectedReview(p)
	exec("UPDATE users SET frozen_balance=2 WHERE id=$1", user)
	require.True(t, read().FundsPending)
	require.Empty(t, read().Snapshot)
	_, err := r.ChangePersonalTransferReview(ctx, admin, user, old)
	require.ErrorIs(t, err, service.ErrPersonalTransferReviewChanged)
	exec("UPDATE users SET frozen_balance=0 WHERE id=$1", user)
	exec(`INSERT INTO usage_billing_events(request_id,api_key_id,request_fingerprint,schema_version,payload,observed_at,state)
        VALUES('bill',5,'fingerprint',1,jsonb_build_object('command',jsonb_build_object('UserID',$1::bigint,'funding_lease_id','historical-1','BalanceCost',1)),now(),'pending')`, user)
	p = read()
	require.True(t, p.FundsPending)
	require.Len(t, p.Candidates, 1)
	exec("UPDATE usage_billing_events SET state='blocked' WHERE request_id='bill'")
	_, err = r.ChangePersonalTransferReview(ctx, admin, user, old)
	require.ErrorIs(t, err, service.ErrPersonalTransferReviewChanged)
	require.Empty(t, read().History)
	latest := selectedReview(read())
	_, err = r.ChangePersonalTransferReview(ctx, admin, user, latest)
	require.NoError(t, err)
	require.EqualValues(t, 4, read().Review)
	// UUID trace + key + WebSocket turn are for diagnosis only.
	trace := uuid.New()
	reqCtx := context.WithValue(ctx, ctxkey.ClientRequestID, trace.String())
	keys := &service.APIKeyService{}
	keys.SetCollaboration(service.NewTeamService(r, nil, nil, service.NewSettingService(&teamDepositSettings{db: db}, nil)), nil)
	req, done, err := keys.BeginTeamRequest(reqCtx, &service.APIKey{ID: 11, UserID: user})
	require.NoError(t, err)
	defer done()
	turns := service.NewPersonalBillingTurns(req)
	require.NotNil(t, turns)
	defer turns.Close()
	require.NoError(t, turns.Begin(ctx, 2))
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(DISTINCT origin_turn) FROM personal_transfer_leases WHERE user_id=$1
        AND origin_client_request_id=$2 AND origin_api_key_id=11 AND origin_turn IN (1,2) AND funding_state='active'`, user, trace).Scan(&count))
	require.Equal(t, 2, count)
	exec("UPDATE personal_transfer_leases SET created_at=now()-interval '20 minutes' WHERE origin_client_request_id=$1", trace)
	p = read()
	require.Empty(t, p.Candidates)
	require.Len(t, p.Traces, 4)
	var seen []int
	for _, row := range p.Traces {
		if row.ClientRequestID != nil {
			require.Equal(t, trace.String(), *row.ClientRequestID)
			require.NotNil(t, row.APIKeyID)
			require.NotNil(t, row.Turn)
			require.EqualValues(t, 11, *row.APIKeyID)
			seen = append(seen, *row.Turn)
		}
	}
	require.ElementsMatch(t, []int{1, 2}, seen)
}

func TestTeamWorkspaceHistoricDepositAdminWallet(t *testing.T) {
	ctx := t.Context()
	db, _, user, _ := teamBillingFixture(t)
	r := &teamRepository{db: db}
	seedTransferReview(t, db, user, 101)
	changeRole := func(role string) {
		t.Helper()
		_, err := db.ExecContext(ctx, "UPDATE users SET role=$1 WHERE id=$2", role, user)
		require.NoError(t, err)
	}
	changeRole("admin")
	read := func() *service.PersonalTransferReview {
		t.Helper()
		p, err := r.PersonalTransferReview(ctx, user, user)
		require.NoError(t, err)
		return p
	}
	p := read()
	require.Len(t, p.Candidates, 100)
	require.True(t, p.HasMore)
	first := selectedReview(p)
	_, err := r.ChangePersonalTransferReview(ctx, user, user, first)
	require.NoError(t, err)
	p = read()
	require.Len(t, p.Candidates, 1)
	require.False(t, p.HasMore)
	require.Equal(t, "historical-1", p.Candidates[0].ID)
	// An identifier alone must not match a different lease.
	_, err = db.ExecContext(ctx, "UPDATE personal_transfer_leases SET created_at=created_at+interval '1 second' WHERE user_id=$1 AND id='historical-2'", user)
	require.NoError(t, err)
	_, err = r.ChangePersonalTransferReview(ctx, user, user, selectedReview(p))
	require.ErrorIs(t, err, service.ErrPersonalTransferReviewChanged)
	p = read()
	require.Len(t, p.Candidates, 2)
	require.EqualValues(t, 2, p.Review)
	changeRole("user")
	_, err = r.ChangePersonalTransferReview(ctx, user, user, selectedReview(p))
	require.ErrorIs(t, err, service.ErrTeamForbidden)
}
