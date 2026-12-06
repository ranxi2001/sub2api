//go:build integration

package repository

import (
	"context"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestAIOpsEmergencyPostgresEvidenceAndAtomicOpening(t *testing.T) {
	suffix := uuid.NewString()
	ctx := context.Background()
	now := time.Now().UTC()
	user := mustCreateUser(t, integrationEntClient, &service.User{Email: "emergency-" + suffix + "@test.invalid"})
	group := mustCreateGroup(t, integrationEntClient, &service.Group{Name: "emergency-" + suffix, Platform: service.PlatformOpenAI})
	key := mustCreateApiKey(t, integrationEntClient, &service.APIKey{UserID: user.ID, Key: "fixture-" + suffix, Name: "synthetic"})
	a := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "backup-" + suffix, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: false, Concurrency: 10})
	var policyID int64
	var originalPolicy []byte
	require.NoError(t, integrationDB.QueryRow(`SELECT config FROM ai_ops_policy WHERE id=1`).Scan(&originalPolicy))
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(`UPDATE ai_ops_policy SET config=$1 WHERE id=1`, string(originalPolicy))
		_, _ = integrationDB.Exec(`DELETE FROM ai_ops_capacity_incidents WHERE policy_id=$1`, policyID)
		_, _ = integrationDB.Exec(`DELETE FROM ai_ops_fallback_policies WHERE id=$1`, policyID)
		_, _ = integrationDB.Exec(`DELETE FROM scheduler_outbox WHERE account_id=$1`, a.ID)
		_, _ = integrationDB.Exec(`DELETE FROM ops_error_logs WHERE group_id=$1`, group.ID)
		_, _ = integrationDB.Exec(`DELETE FROM usage_logs WHERE group_id=$1`, group.ID)
		_, _ = integrationDB.Exec(`DELETE FROM account_groups WHERE account_id=$1`, a.ID)
		_, _ = integrationDB.Exec(`DELETE FROM accounts WHERE id=$1`, a.ID)
		_, _ = integrationDB.Exec(`DELETE FROM api_keys WHERE id=$1`, key.ID)
		_, _ = integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, group.ID)
		_, _ = integrationDB.Exec(`DELETE FROM users WHERE id=$1`, user.ID)
	})
	model := "gpt-test"
	credentials := map[string]any{"api_key": "synthetic-only", "model_mapping": map[string]string{model: model}}
	extra := map[string]any{"upstream_billing_probe": map[string]any{"status": "ok", "balance": map[string]any{"status": "ok", "received_at": now.Add(-time.Minute), "fresh_until": now.Add(time.Hour), "data": map[string]any{"remaining": 10, "unit": "USD", "is_valid": true}}}}
	_, err := integrationDB.Exec(`UPDATE accounts SET credentials=$2,extra=$3,schedulable=false WHERE id=$1`, a.ID, aiOpsJSON(credentials), aiOpsJSON(extra))
	require.NoError(t, err)
	_, err = integrationDB.Exec(`INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)`, a.ID, group.ID)
	require.NoError(t, err)
	var requestID string
	for i := 0; i < 3; i++ {
		requestID = uuid.NewString()
		_, err = integrationDB.Exec(`INSERT INTO ops_error_logs(request_id,user_id,api_key_id,group_id,model,status_code,error_type,error_message,error_source,error_owner,error_phase,created_at)
 VALUES($1,$2,$3,$4,$5,404,'model_not_found',$6,'client_request','client','request',$7)`, requestID, user.ID, key.ID, group.ID, model, fmt.Sprintf("Model %q is not supported by any configured account in this group", model), now.Add(-time.Second))
		require.NoError(t, err)
	}
	// A retained error plus usage must remain one displayed request with an explicit usage flag.
	_, err = integrationDB.Exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, user.ID, key.ID, a.ID, group.ID, "client:"+requestID, model, now.Add(-time.Second))
	require.NoError(t, err)
	repo := &accountRepository{sql: integrationDB}
	scope := service.AIOpsScope{GroupID: group.ID, Model: model, Start: now.Add(-time.Minute), End: now}
	evidence, err := repo.AIOpsFoundation(ctx, scope)
	require.NoError(t, err)
	require.EqualValues(t, 3, evidence.CapacityErrors)
	require.Zero(t, evidence.EligibleCount)
	require.Len(t, evidence.Requests, 3)
	require.True(t, evidence.Candidates[0].BackupEligible, "candidate reasons: %v", evidence.Candidates[0].Reasons)
	p, err := repo.SaveAIOpsFallbackPolicy(ctx, service.AIOpsFallbackPolicy{GroupID: group.ID, Model: model, Mode: "automatic", Backups: []service.AIOpsBackup{{AccountID: a.ID, Revision: evidence.Candidates[0].Revision}}, MinErrors: 3, ConfirmationSeconds: 15, CooldownSeconds: 60, DailyLimit: 100}, user.ID)
	require.NoError(t, err)
	policyID = p.ID
	_, err = integrationDB.Exec(`UPDATE ai_ops_policy SET config=jsonb_set(config,'{halted}','false') WHERE id=1`)
	require.NoError(t, err)
	require.NoError(t, repo.aiOpsEmergencyPolicyTick(ctx, p, true))
	var raw []byte
	require.NoError(t, integrationDB.QueryRow(`SELECT data FROM ai_ops_capacity_incidents WHERE policy_id=$1`, p.ID).Scan(&raw))
	// Move only confirmation timestamps; do not generate paid requests or wait on wall time.
	_, err = integrationDB.Exec(`UPDATE ai_ops_capacity_incidents SET data=jsonb_set(data,'{first_observed}',to_jsonb($2::timestamptz)) WHERE policy_id=$1`, p.ID, now.Add(-30*time.Second))
	require.NoError(t, err)
	// Reject outbox insertion once: scheduling and incident changes must both roll back.
	fn := fmt.Sprintf("ai_emergency_fail_%d", a.ID)
	_, err = integrationDB.Exec(fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.account_id=%d THEN RAISE EXCEPTION 'synthetic outbox failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER %s BEFORE INSERT ON scheduler_outbox FOR EACH ROW EXECUTE FUNCTION %s()`, fn, a.ID, fn, fn))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(fmt.Sprintf(`DROP TRIGGER IF EXISTS %s ON scheduler_outbox; DROP FUNCTION IF EXISTS %s()`, fn, fn))
	})
	require.Error(t, repo.aiOpsEmergencyPolicyTick(ctx, p, true))
	var rolledBack bool
	require.NoError(t, integrationDB.QueryRow(`SELECT schedulable FROM accounts WHERE id=$1`, a.ID).Scan(&rolledBack))
	require.False(t, rolledBack)
	_, err = integrationDB.Exec(fmt.Sprintf(`DROP TRIGGER %s ON scheduler_outbox; DROP FUNCTION %s()`, fn, fn))
	require.NoError(t, err)
	require.NoError(t, repo.aiOpsEmergencyPolicyTick(ctx, p, true))
	var sched bool
	require.NoError(t, integrationDB.QueryRow(`SELECT schedulable FROM accounts WHERE id=$1`, a.ID).Scan(&sched))
	require.True(t, sched)
	var count int
	require.NoError(t, integrationDB.QueryRow(`SELECT COUNT(*) FROM scheduler_outbox WHERE account_id=$1`, a.ID).Scan(&count))
	require.GreaterOrEqual(t, count, 1)
	require.NoError(t, repo.aiOpsEmergencyPolicyTick(ctx, p, true))
	require.NoError(t, integrationDB.QueryRow(`SELECT COUNT(*) FROM ai_ops_capacity_incidents WHERE policy_id=$1`, p.ID).Scan(&count))
	require.Equal(t, 1, count)
}
