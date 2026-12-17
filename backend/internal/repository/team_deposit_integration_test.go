//go:build integration

package repository

import (
	"context"
	"database/sql"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

type teamDepositSettings struct {
	service.SettingRepository
	db *sql.DB
}

func (p *teamDepositSettings) GetValue(ctx context.Context, key string) (string, error) {
	var v string
	err := p.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=$1", key).Scan(&v)
	return v, err
}

func TestTeamWorkspaceDepositConcurrentReservations(t *testing.T) {
	ctx := t.Context()
	db, team, user, _ := teamBillingFixture(t)
	var key int64
	require.NoError(t, db.QueryRowContext(ctx, "INSERT INTO api_keys(user_id,key,name) VALUES($1,$2,'test-personal') RETURNING id", user, uuid.NewString()).Scan(&key))
	runtime := &teamRepository{db: db}
	bill := NewUsageBillingRepository(nil, db)
	keys := &service.APIKeyService{}
	keys.SetCollaboration(service.NewTeamService(runtime, nil, nil, service.NewSettingService(&teamDepositSettings{db: db}, nil)), nil)
	start := func() (*service.TeamRequest, func()) {
		req, done, err := keys.BeginTeamRequest(ctx, &service.APIKey{ID: key, UserID: user})
		require.NoError(t, err)
		lease := service.TeamRequestFromContext(req)
		require.NotNil(t, lease)
		return lease, done
	}

	team2 := enableDepositTeam(t, db, user)
	batch := uuid.NewString()
	hold := &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageHoldRequestID(batch), BatchID: batch, APIKeyID: key, UserID: user, HoldAmount: 4, MonetaryVersion: 2}
	_, err := bill.ReserveBatchImageBalance(ctx, hold)
	require.NoError(t, err)
	l1, end1 := start()
	l2, end2 := start()
	defer end1()
	defer end2()
	deposit := func(target int64, n int64, ref string) (*service.TeamWalletTransferResult, error) {
		return runtime.DepositToTeamAtomic(ctx, target, user, decimal.NewFromInt(n), ref, "synthetic")
	}
	_, err = deposit(team, 1, uuid.NewString())
	require.ErrorIs(t, err, service.ErrTeamUnsettledPersonalBilling)
	initial, err := runtime.PreviewTeamDeposit(ctx, team, user)
	require.NoError(t, err)
	require.Equal(t, int64(2), initial.Waiting)
	require.Zero(t, initial.Available)
	require.NoError(t, l1.ReservePersonalCharge(ctx, user, 6))
	require.NoError(t, l2.ReservePersonalCharge(ctx, user, 4))
	preview, err := runtime.PreviewTeamDeposit(ctx, team, user)
	require.NoError(t, err)
	require.Equal(t, service.TeamDepositPreview{Balance: 96, Frozen: 4, Reserved: 10, Available: 86, Active: 2}, *preview)
	require.ErrorIs(t, l1.ReservePersonalCharge(ctx, user, 87), service.ErrInsufficientBalance)
	// A new batch cannot freeze the same money reserved for active requests.
	other := uuid.NewString()
	_, err = bill.ReserveBatchImageBalance(ctx, &service.BatchImageBalanceHoldCommand{
		RequestID: service.BatchImageHoldRequestID(other), BatchID: other,
		APIKeyID: key, UserID: user, HoldAmount: 87, MonetaryVersion: 2,
	})
	require.ErrorIs(t, err, service.ErrBatchImageInsufficientBalance)
	after, err := runtime.PreviewTeamDeposit(ctx, team, user)
	require.NoError(t, err)
	require.Equal(t, preview, after)
	_, err = deposit(team, 87, uuid.NewString())
	require.ErrorIs(t, err, service.ErrTeamUserInsufficientFunds)
	type report struct {
		target int64
		ref    string
		err    error
	}
	ch := make(chan report, 2)
	goSignal := make(chan struct{})
	for _, tid := range []int64{team, team2} {
		go func() {
			<-goSignal
			ref := uuid.NewString()
			_, e := deposit(tid, 60, ref)
			ch <- report{tid, ref, e}
		}()
	}
	close(goSignal)
	ok, failed := <-ch, <-ch
	if ok.err != nil {
		ok, failed = failed, ok
	}
	require.NoError(t, ok.err)
	require.ErrorIs(t, failed.err, service.ErrTeamUserInsufficientFunds)
	retry, err := deposit(ok.target, 60, ok.ref)
	require.NoError(t, err)
	require.True(t, retry.IdempotentReplay)
	_, err = deposit(team, 26, uuid.NewString())
	require.NoError(t, err)
	_, err = deposit(team, 1, uuid.NewString())
	require.ErrorIs(t, err, service.ErrTeamUserInsufficientFunds)
	settle := func(l *service.TeamRequest, cost float64) {
		cmd := &service.UsageBillingCommand{UserID: user, APIKeyID: key, RequestID: uuid.NewString(), FundingLeaseID: l.LeaseID(), BalanceCost: cost, QuotedActualCost: &cost}
		for i := 0; i < 2; i++ {
			got, err := bill.Apply(ctx, cmd)
			require.NoError(t, err)
			require.Equal(t, i == 0, got.Applied)
		}
	}
	settle(l1, 3)
	settle(l2, 2)
	capture := *hold
	capture.RequestID = service.BatchImageCaptureRequestID(batch)
	capture.RequestFingerprint = ""
	capture.ActualAmount = 2
	_, err = bill.CaptureBatchImageBalance(ctx, &capture)
	require.NoError(t, err)
	var balance, frozen, transferred float64
	var n, leases int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT balance,frozen_balance,(SELECT COUNT(*) FROM personal_transfer_leases WHERE user_id=$1) FROM users WHERE id=$1", user).Scan(&balance, &frozen, &leases))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT sum(amount),count(*) FROM team_wallet_ledger WHERE actor_user_id=$1 AND action='deposit'", user).Scan(&transferred, &n))
	require.Equal(t, float64(7), balance)
	require.Zero(t, frozen)
	require.Zero(t, leases)
	require.Equal(t, float64(86), transferred)
	require.Equal(t, 2, n)
}

func enableDepositTeam(t *testing.T, db *sql.DB, user int64) int64 {
	t.Helper()
	ctx := t.Context()
	var team int64
	require.NoError(t, db.QueryRowContext(ctx, "INSERT INTO teams(name,owner_user_id,balance) VALUES('Parallel fixture',$1,0) RETURNING id", user).Scan(&team))
	_, err := db.ExecContext(ctx, "INSERT INTO team_members(team_id,user_id,role) VALUES ($1,$2,'owner')", team, user)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE settings SET value='true' WHERE key='teams_enabled'")
	require.NoError(t, err)
	return team
}

func TestTeamWorkspaceDepositUnknownFundsAndPermissions(t *testing.T) {
	ctx := t.Context()
	db, team, user, _ := teamBillingFixture(t)
	repo := &teamRepository{db: db}
	exec := func(query string, params ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, params...)
		require.NoError(t, err)
	}
	preview := func() *service.TeamDepositPreview {
		t.Helper()
		p, err := repo.PreviewTeamDeposit(ctx, team, user)
		require.NoError(t, err)
		return p
	}
	requireBlocked := func() {
		t.Helper()
		require.Zero(t, preview().Available)
		_, err := repo.DepositToTeamAtomic(ctx, team, user, decimal.NewFromInt(1), uuid.NewString(), "")
		require.ErrorIs(t, err, service.ErrTeamUnsettledPersonalBilling)
	}
	// An old binary has no funding state or price. Even an ancient row needs proof.
	exec("INSERT INTO personal_transfer_leases(id,user_id,created_at) VALUES('legacy',$1,now()-interval '30 days')", user)
	require.Equal(t, int64(1), preview().Review)
	requireBlocked()
	require.ErrorIs(t, repo.ReservePersonalTransfer(ctx, user, "legacy", decimal.Zero), service.ErrBillingServiceUnavailable)
	require.NoError(t, repo.EndPersonalTransferLease(ctx, "legacy"))
	started, err := repo.BeginPersonalTransferLease(ctx, user, "uncertain", service.PersonalLeaseOrigin{})
	require.NoError(t, err)
	require.True(t, started)
	require.Equal(t, int64(1), preview().Waiting)
	require.NoError(t, repo.MarkPersonalTransferUncertain(ctx, "uncertain"))
	require.Equal(t, int64(1), preview().Review)
	requireBlocked()
	require.NoError(t, repo.EndPersonalTransferLease(ctx, "uncertain"))
	exec("UPDATE users SET frozen_balance=1 WHERE id=$1", user)
	require.True(t, preview().FrozenMismatch)
	requireBlocked()
	exec("UPDATE users SET frozen_balance=0 WHERE id=$1", user)
	exec("INSERT INTO auto_credit_ledger(user_id,epoch,trigger_identity,amount,balance_before,balance_after) VALUES($1,1,'deposit',3,97,100)", user)
	exec("INSERT INTO billing_balance_pending(user_id,stripe,amount_usd,event_count) VALUES($1,1,0.00000001,1)", user)
	require.Equal(t, 3.00000001, preview().Pending)
	require.Equal(t, 96.99999999, preview().Available)
	_, err = repo.DepositToTeamAtomic(ctx, team, user, decimal.NewFromInt(97), uuid.NewString(), "")
	require.ErrorIs(t, err, service.ErrTeamUserInsufficientFunds)
	started, err = repo.BeginPersonalTransferLease(ctx, user, "credit-for-usage", service.PersonalLeaseOrigin{})
	require.NoError(t, err)
	require.True(t, started)
	require.NoError(t, repo.ReservePersonalTransfer(ctx, user, "credit-for-usage", decimal.NewFromInt(97)))
	require.Zero(t, preview().Available)
	require.NoError(t, repo.EndPersonalTransferLease(ctx, "credit-for-usage"))
	exec("UPDATE teams SET status='disabled',balance=-2 WHERE id=$1", team)
	require.Equal(t, 2.0, preview().Available)
	exec("UPDATE team_members SET role='admin' WHERE team_id=$1", team)
	_, err = repo.PreviewTeamDeposit(ctx, team, user)
	require.ErrorIs(t, err, service.ErrTeamDisabled)
	exec("UPDATE teams SET status='active' WHERE id=$1", team)
	require.Equal(t, 96.99999999, preview().Available)
	exec("UPDATE team_members SET role='member' WHERE team_id=$1", team)
	_, err = repo.PreviewTeamDeposit(ctx, team, user)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
}

func TestTeamWorkspaceDepositFailedUsageRecovery(t *testing.T) {
	ctx := t.Context()
	billing, cmd, usage, _ := durableBillingFixture(t)
	db := billing.db
	team := enableDepositTeam(t, db, cmd.UserID)
	repo := &teamRepository{db: db}
	cmd.FundingLeaseID = uuid.NewString()
	started, err := repo.BeginPersonalTransferLease(ctx, cmd.UserID, cmd.FundingLeaseID, service.PersonalLeaseOrigin{})
	require.NoError(t, err)
	require.True(t, started)
	_, err = db.ExecContext(ctx, `CREATE FUNCTION fail_deposit_charge() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'charge interrupted'; END $$;
 CREATE TRIGGER fail_charge BEFORE UPDATE OF balance ON users FOR EACH ROW EXECUTE FUNCTION fail_deposit_charge()`)
	require.NoError(t, err)
	_, err = billing.ApplyUsage(ctx, &cmd, &usage)
	require.ErrorContains(t, err, "charge interrupted")
	require.NoError(t, repo.MarkPersonalTransferUncertain(ctx, cmd.FundingLeaseID))
	_, err = db.ExecContext(ctx, "DROP TRIGGER fail_charge ON users")
	require.NoError(t, err)
	p, err := repo.PreviewTeamDeposit(ctx, team, cmd.UserID)
	require.NoError(t, err)
	require.Equal(t, service.TeamDepositPreview{Balance: 100, Pending: 1, Available: 99, Active: 1}, *p)
	_, err = repo.DepositToTeamAtomic(ctx, team, cmd.UserID, decimal.NewFromInt(99), uuid.NewString(), "")
	require.NoError(t, err)
	fresh := &usageBillingRepository{db: db}
	pending, err := fresh.PendingUsageBilling(ctx, 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	for i := range 2 {
		got, err := fresh.RecoverStagedUsageBilling(ctx, pending[0])
		require.NoError(t, err)
		require.Equal(t, i == 0, got.Result.Applied)
	}
	p, err = repo.PreviewTeamDeposit(ctx, team, cmd.UserID)
	require.NoError(t, err)
	require.Equal(t, service.TeamDepositPreview{}, *p)
	replay, err := billing.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.False(t, replay.Result.Applied)
	// No lease survives a committed debit. A late handoff must not create debt.
	cmd.RequestID = uuid.NewString()
	usage.RequestID = cmd.RequestID
	cmd.RequestFingerprint = ""
	created, err := fresh.stageUsageBilling(ctx, &cmd, &usage, true)
	require.NoError(t, err)
	require.False(t, created)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM usage_billing_events WHERE request_id=$1", cmd.RequestID).Scan(&count))
	require.Zero(t, count)
}

func TestTeamWorkspaceDepositVideoHandoff(t *testing.T) {
	ctx, billing, v, user := videoPrechargeFixture(t)
	db := billing.db
	team := enableDepositTeam(t, db, user.ID)
	repo := &teamRepository{db: db}
	keys := &service.APIKeyService{}
	keys.SetCollaboration(service.NewTeamService(repo, nil, nil, service.NewSettingService(&teamDepositSettings{db: db}, nil)), nil)
	req, done, err := keys.BeginTeamRequest(ctx, &service.APIKey{ID: v.Task.APIKeyID, UserID: user.ID})
	require.NoError(t, err)
	defer done()
	lease := service.TeamRequestFromContext(req)
	require.True(t, lease.Personal())
	require.NoError(t, lease.ReservePersonalCharge(ctx, user.ID, v.Amount))
	p, err := repo.PreviewTeamDeposit(ctx, team, user.ID)
	require.NoError(t, err)
	require.Equal(t, service.TeamDepositPreview{Balance: 10, Reserved: 2, Available: 8, Active: 1}, *p)
	_, err = repo.DepositToTeamAtomic(ctx, team, user.ID, decimal.NewFromInt(8), uuid.NewString(), "")
	require.NoError(t, err)
	video := &videoTaskRepository{db: db}
	require.NoError(t, video.ReserveVideo(req, v, "deposit-video"))
	p, err = repo.PreviewTeamDeposit(ctx, team, user.ID)
	require.NoError(t, err)
	require.Equal(t, service.TeamDepositPreview{Frozen: 2}, *p)
}

func TestTeamWorkspaceDepositPriorityWindow(t *testing.T) {
	ctx := t.Context()
	db, team, user, _ := teamBillingFixture(t)
	repo := &teamRepository{db: db}
	svc := service.NewTeamService(repo, nil, nil, nil)
	active := func() bool {
		var found bool
		err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM team_deposit_windows WHERE user_id=$1 AND expires_at>now())", user).Scan(&found)
		return err == nil && found
	}
	begin := func(id string) {
		t.Helper()
		ok, err := repo.BeginPersonalTransferLease(ctx, user, id, service.PersonalLeaseOrigin{})
		require.NoError(t, err)
		require.True(t, ok)
	}
	begin("first")
	preview, err := svc.DepositPreview(ctx, team, user)
	require.NoError(t, err)
	require.Equal(t, 100.0, preview.WaitingLimit)
	ref := uuid.NewString()
	_, err = svc.DepositToTeam(ctx, team, user, 60, ref, "")
	require.ErrorIs(t, err, service.ErrTeamUnsettledPersonalBilling)
	require.False(t, active(), "legacy POST never queues new requests")
	submit := func(c context.Context, amount float64, id string) <-chan error {
		result := make(chan error, 1)
		go func() {
			_, err := svc.DepositAfterSettlement(c, team, user, amount, id, "")
			result <- err
		}()
		return result
	}
	result := submit(ctx, 60, ref)
	require.Eventually(t, active, 3*time.Second, 10*time.Millisecond)
	_, err = repo.WaitForPersonalCharges(ctx, user)
	require.ErrorIs(t, err, service.ErrTeamUnsettledPersonalBilling)
	next := make(chan error, 1)
	go func() {
		_, err := repo.BeginPersonalTransferLease(ctx, user, "next", service.PersonalLeaseOrigin{})
		next <- err
	}()
	select {
	case err := <-next:
		t.Fatalf("new admission overtook the verified deposit: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, repo.EndPersonalTransferLease(ctx, "first"))
	require.NoError(t, <-result)
	require.NoError(t, <-next)
	require.False(t, active())
	preview, err = svc.DepositPreview(ctx, team, user)
	require.NoError(t, err)
	require.Equal(t, 40.0, preview.Balance)
	require.Equal(t, int64(1), preview.Waiting)
	replay, err := svc.DepositAfterSettlement(ctx, team, user, 60, ref, "")
	require.NoError(t, err)
	require.True(t, replay.IdempotentReplay)
	require.False(t, active())

	// Settlement reduces the balance while we wait. Do not shrink a confirmed amount.
	result = submit(ctx, 40, uuid.NewString())
	require.Eventually(t, active, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, repo.ReservePersonalTransfer(ctx, user, "next", decimal.NewFromInt(1)))
	require.ErrorIs(t, <-result, service.ErrTeamUserInsufficientFunds)
	require.False(t, active())
	begin("cancel")
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result = submit(cancelCtx, 1, uuid.NewString())
	require.Eventually(t, active, 3*time.Second, 10*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-result, context.Canceled)
	require.False(t, active())
	require.NoError(t, repo.EndPersonalTransferLease(ctx, "cancel"))
	// A crashed waiter can never block a future API call or cause a transfer.
	_, err = db.ExecContext(ctx, "INSERT INTO team_deposit_windows(user_id,token,expires_at) VALUES($1,$2,now()-interval '1 second')", user, uuid.NewString())
	require.NoError(t, err)
	begin("after-crash")
	preview, err = svc.DepositPreview(ctx, team, user)
	require.NoError(t, err)
	require.Equal(t, 40.0, preview.Balance)
	require.Equal(t, 39.0, preview.WaitingLimit)
	// Timeout does not release a real bill or schedule a later transfer.
	_, err = svc.DepositAfterSettlement(ctx, team, user, 2, uuid.NewString(), "")
	require.ErrorIs(t, err, service.ErrTeamUnsettledPersonalBilling)
	require.False(t, active())
	preview, err = svc.DepositPreview(ctx, team, user)
	require.NoError(t, err)
	require.Equal(t, int64(1), preview.Waiting)
	require.Equal(t, 40.0, preview.Balance)
}

func TestTeamWorkspaceDepositRechecksWaitingAdmin(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	db, team, owner, _ := teamBillingFixture(t)
	repo := &teamRepository{db: db}
	svc := service.NewTeamService(repo, nil, nil, nil)
	var admin int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,balance)
		VALUES ($1,'fixture',30) RETURNING id`, uuid.NewString()+"@example.invalid").Scan(&admin))
	_, err := db.ExecContext(ctx, "INSERT INTO team_members(team_id,user_id,role) VALUES($1,$2,'admin')", team, admin)
	require.NoError(t, err)
	acquired, err := repo.BeginPersonalTransferLease(ctx, admin, "waiting-admin", service.PersonalLeaseOrigin{})
	require.NoError(t, err)
	require.True(t, acquired)

	ref := uuid.NewString()
	result := make(chan error, 1)
	go func() {
		_, err := svc.DepositAfterSettlement(ctx, team, admin, 10, ref, "")
		result <- err
	}()
	require.Eventually(t, func() bool {
		var active bool
		return db.QueryRowContext(ctx, "SELECT expires_at>now() FROM team_deposit_windows WHERE user_id=$1", admin).Scan(&active) == nil && active
	}, 3*time.Second, 10*time.Millisecond)

	// Priority is personal. A teammate can still start an unrelated request.
	other, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	acquired, err = repo.BeginPersonalTransferLease(other, owner, "unrelated-owner", service.PersonalLeaseOrigin{})
	require.NoError(t, err)
	require.True(t, acquired)
	_, err = db.ExecContext(ctx, "UPDATE team_members SET role='member' WHERE team_id=$1 AND user_id=$2", team, admin)
	require.NoError(t, err)
	require.NoError(t, repo.EndPersonalTransferLease(ctx, "waiting-admin"))
	require.ErrorIs(t, <-result, service.ErrTeamForbidden)

	// Demotion must abort the payment, clear only this window and keep the
	// owner's in-flight request protected.
	var personal, wallet float64
	var window, transferred, ownerActive bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT u.balance, t.balance,
		EXISTS (SELECT 1 FROM team_deposit_windows WHERE user_id=u.id),
		EXISTS (SELECT 1 FROM team_wallet_ledger WHERE team_id=t.id AND ref_id=$3),
		EXISTS (SELECT 1 FROM personal_transfer_leases WHERE user_id=t.owner_user_id AND id='unrelated-owner')
		FROM users u, teams t WHERE u.id=$1 AND t.id=$2`, admin, team, ref).
		Scan(&personal, &wallet, &window, &transferred, &ownerActive))
	require.Equal(t, 30.0, personal)
	require.Equal(t, 20.0, wallet)
	require.False(t, window)
	require.False(t, transferred)
	require.True(t, ownerActive)
	require.NoError(t, repo.EndPersonalTransferLease(ctx, "unrelated-owner"))
}

func TestTeamWorkspaceDepositBatchReceiptsAndLegacyReplay(t *testing.T) {
	ctx := t.Context()
	billing, cmd, usage, _ := durableBillingFixture(t)
	db := billing.db
	team := enableDepositTeam(t, db, cmd.UserID)
	repo := &teamRepository{db: db}
	begin := func(id string) {
		t.Helper()
		ok, err := repo.BeginPersonalTransferLease(ctx, cmd.UserID, id, service.PersonalLeaseOrigin{})
		require.NoError(t, err)
		require.True(t, ok)
	}
	count := func(want int) {
		t.Helper()
		var n int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM personal_transfer_leases WHERE user_id=$1", cmd.UserID).Scan(&n))
		require.Equal(t, want, n)
	}
	var commands []*service.UsageBillingCommand
	var keys []service.UsageBillingEventKey
	for i := range 2 {
		c := cmd
		c.RequestID = uuid.NewString()
		c.FundingLeaseID = uuid.NewString()
		begin(c.FundingLeaseID)
		direct := c
		commands = append(commands, &direct)
		c.RequestID = uuid.NewString()
		c.FundingLeaseID = "staged-" + strconv.Itoa(i)
		begin(c.FundingLeaseID)
		usage.RequestID = c.RequestID
		require.NoError(t, billing.StageUsageBilling(ctx, &c, &usage))
		keys = append(keys, service.UsageBillingEventKey{RequestID: c.RequestID, APIKeyID: c.APIKeyID})
	}
	count(4)
	_, err := billing.ApplyBatch(ctx, commands)
	require.NoError(t, err)
	count(2)
	_, err = billing.applyStagedUsageBillingBatch(ctx, strconv.FormatInt(cmd.UserID, 10), keys)
	require.NoError(t, err)
	count(0)
	// A rejected or replayed command cannot release a fresh reservation.
	begin("replay")
	commands[0].FundingLeaseID = "replay"
	out, err := billing.ApplyBatch(ctx, commands)
	require.NoError(t, err)
	require.False(t, out[0].Result.Applied)
	count(1)
	require.NoError(t, repo.EndPersonalTransferLease(ctx, "replay"))

	// Reproduce old aggregated writers that left the leases behind. One
	// receipt is already in the archive. Read-only preview must not mutate.
	_, err = db.ExecContext(ctx, `INSERT INTO personal_transfer_leases(id,user_id,created_at)
		SELECT payload->'command'->>'funding_lease_id',$1,staged_at FROM usage_billing_events
		WHERE api_key_id=$2 AND state='applied'`, cmd.UserID, cmd.APIKeyID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `WITH moved AS (
		DELETE FROM usage_billing_dedup WHERE request_id=$1 AND api_key_id=$2
		RETURNING request_id,api_key_id,request_fingerprint,created_at)
		INSERT INTO usage_billing_dedup_archive(request_id,api_key_id,request_fingerprint,created_at) SELECT * FROM moved`, keys[1].RequestID, cmd.APIKeyID)
	require.NoError(t, err)
	p, err := repo.PreviewTeamDeposit(ctx, team, cmd.UserID)
	require.NoError(t, err)
	require.Equal(t, service.TeamDepositPreview{Balance: 96, Available: 96}, *p)
	count(2)
	_, err = repo.DepositToTeamAtomic(ctx, team, cmd.UserID, decimal.NewFromInt(97), uuid.NewString(), "")
	require.ErrorIs(t, err, service.ErrTeamUserInsufficientFunds)
	count(2)
	_, err = repo.DepositToTeamAtomic(ctx, team, cmd.UserID, decimal.NewFromInt(1), uuid.NewString(), "")
	require.NoError(t, err)
	count(0)

	// A second command with the same funding ID makes the old evidence ambiguous.
	cmd.RequestID = uuid.NewString()
	cmd.FundingLeaseID = "staged-0"
	usage.RequestID = cmd.RequestID
	require.NoError(t, billing.StageUsageBilling(ctx, &cmd, &usage))
	_, err = db.ExecContext(ctx, "INSERT INTO personal_transfer_leases(id,user_id,created_at) VALUES($1,$2,now()-interval '1 day')", cmd.FundingLeaseID, cmd.UserID)
	require.NoError(t, err)
	_, err = repo.DepositToTeamAtomic(ctx, team, cmd.UserID, decimal.NewFromInt(1), uuid.NewString(), "")
	require.ErrorIs(t, err, service.ErrTeamUnsettledPersonalBilling)
	count(1)
}
