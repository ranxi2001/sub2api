package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

func laterPersonalDebits(commands []*service.UsageBillingCommand, applied []bool) map[int]decimal.Decimal {
	var offsets map[int]decimal.Decimal
	for index, cmd := range commands {
		if applied[index] && cmd.AgentPricing != nil && cmd.AgentPricing.SubsiteID != nil {
			offsets = make(map[int]decimal.Decimal)
			break
		}
	}
	if offsets == nil {
		return nil
	}
	total := decimal.Zero
	for index := len(commands) - 1; index >= 0; index-- {
		cmd := commands[index]
		if cmd.AgentPricing != nil {
			offsets[index] = total
		}
		if applied[index] && cmd.TeamID == nil && cmd.BalanceCost > 0 {
			total = total.Add(usageBillingAmount(cmd.BalanceCost))
		}
	}
	return offsets
}

func accrueCommission(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, settlement int64, laterDebits decimal.Decimal) error {
	terms := cmd.AgentPricing
	if cmd.TeamID != nil || cmd.BalanceCost <= 0 {
		return nil
	}
	var net, percent decimal.Decimal
	var self bool
	var days int
	err := tx.QueryRowContext(ctx, `SELECT u.balance-COALESCE((SELECT sum(amount) FROM auto_credit_ledger WHERE user_id=u.id AND status='pending'),0),
 s.rebate_mode='self' AND g.upstream_subsite_id IS NOT DISTINCT FROM s.id AND
 ($4::bigint=0 OR EXISTS(SELECT 1 FROM accounts WHERE id=$4 AND upstream_subsite_id=s.id)),
 COALESCE((SELECT value::int FROM settings WHERE key='commission_freeze_days'),7),
 COALESCE((SELECT value::numeric FROM settings WHERE key='commission_platform_percent'),4)
 FROM users u JOIN subsites s ON s.id=u.subsite_id JOIN groups g ON g.id=$3 WHERE u.id=$1 AND s.id=$2 FOR SHARE OF s`, cmd.UserID, *terms.SubsiteID, terms.GroupID, cmd.AccountID).Scan(&net, &self, &days, &percent)
	if err != nil {
		return err
	}
	source, mode := "usage", "resale"
	if cmd.ImageCount > 0 || cmd.MediaType == "image" {
		source = "image"
	}
	if self {
		mode = "self"
	} else {
		percent = decimal.Zero
	}
	purchase := decimal.NewFromFloat(terms.PurchaseAmount)
	paid, amount := service.CommissionAmount(decimal.NewFromFloat(terms.CustomerCost), purchase, net.Add(laterDebits), percent, self)
	if !amount.IsPositive() {
		return nil
	}
	if self {
		purchase = decimal.Zero
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO subsite_commission_ledger(subsite_id,source,settlement_id,request_id,amount,collected,purchase,rebate_mode,platform_percent,frozen,unlock_at,idempotency_key)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,true,now()+make_interval(days=>$10),$11)`, *terms.SubsiteID, source, settlement, cmd.RequestID, amount, paid, purchase, mode, percent, days, fmt.Sprintf("usage:%d:%s", cmd.APIKeyID, cmd.RequestID))
	return err
}

func lockWallet(ctx context.Context, tx *sql.Tx, site, owner int64) error {
	var found int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM subsites WHERE id=$1 AND ($2::bigint=0 OR (owner_user_id=$2 AND status='active')) FOR NO KEY UPDATE`, site, owner).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrSubsiteForbidden
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO subsite_commission_ledger(subsite_id,source,original_id,request_id,amount,idempotency_key)
 SELECT subsite_id,'unfreeze',id,request_id,amount,'unlock:'||id FROM subsite_commission_ledger sale
 WHERE subsite_id=$1 AND frozen AND amount>0 AND unlock_at<=statement_timestamp()
 AND NOT EXISTS(SELECT 1 FROM subsite_commission_ledger WHERE original_id=sale.id)
 ON CONFLICT(idempotency_key) DO NOTHING`, site)
	return err
}

func reverseCommission(ctx context.Context, tx *sql.Tx, settlement int64, operation string) error {
	var site int64
	err := tx.QueryRowContext(ctx, `SELECT subsite_id FROM subsite_commission_ledger WHERE settlement_id=$1`, settlement).Scan(&site)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = lockWallet(ctx, tx, site, 0); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO subsite_commission_ledger(subsite_id,source,original_id,request_id,amount,frozen,operation_id,idempotency_key)
 SELECT subsite_id,'refund_reversal',id,request_id,-amount,NOT EXISTS(SELECT 1 FROM subsite_commission_ledger WHERE original_id=sale.id AND source='unfreeze'),$2,'refund:'||$2
 FROM subsite_commission_ledger sale WHERE settlement_id=$1 ON CONFLICT(idempotency_key) DO NOTHING`, settlement, operation)
	return err
}

func commissionTotals(ctx context.Context, tx *sql.Tx, site int64) (*service.CommissionWallet, error) {
	wallet := &service.CommissionWallet{Entries: []service.CommissionEntry{}}
	var spent decimal.Decimal
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(CASE WHEN frozen THEN amount WHEN source='unfreeze' THEN -amount ELSE 0 END),0),
 COALESCE(sum(amount) FILTER(WHERE source IN ('usage','image','refund_reversal','admin_adjust')),0),
 COALESCE(sum(amount) FILTER(WHERE source IN ('transfer_balance','redeem_issue')),0)
 FROM subsite_commission_ledger WHERE subsite_id=$1`, site).Scan(&wallet.Frozen, &wallet.Lifetime, &spent)
	net := wallet.Lifetime.Sub(wallet.Frozen).Sub(spent)
	wallet.Available = decimal.Max(decimal.Zero, net)
	wallet.Debt = decimal.Max(decimal.Zero, net.Neg())
	return wallet, err
}

func (repo *subsiteRepository) Wallet(ctx context.Context, filter service.CommissionFilter) (*service.CommissionWallet, error) {
	tx, err := repo.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	wallet := &service.CommissionWallet{Entries: []service.CommissionEntry{}}
	if filter.Site > 0 {
		if err = lockWallet(ctx, tx, filter.Site, 0); err != nil {
			return nil, err
		}
		wallet, err = commissionTotals(ctx, tx, filter.Site)
		if err != nil {
			return nil, err
		}
	} else {
		due, err := tx.QueryContext(ctx, `SELECT DISTINCT subsite_id FROM subsite_commission_ledger sale
 WHERE frozen AND amount>0 AND unlock_at<=statement_timestamp()
 AND NOT EXISTS(SELECT 1 FROM subsite_commission_ledger WHERE original_id=sale.id) ORDER BY subsite_id`)
		if err != nil {
			return nil, err
		}
		var sites []int64
		for due.Next() {
			var id int64
			if err = due.Scan(&id); err != nil {
				_ = due.Close()
				return nil, err
			}
			sites = append(sites, id)
		}
		if err = due.Err(); err != nil {
			return nil, err
		}
		for _, id := range sites {
			if err = lockWallet(ctx, tx, id, 0); err != nil {
				return nil, err
			}
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,subsite_id,source,amount,created_at,unlock_at,pending,COALESCE(request_id,''),COALESCE(operation_id,''),actor_id,COALESCE(reason,''),COALESCE(rebate_mode,''),platform_percent,original_id,settlement_id
 FROM (SELECT sale.*,frozen AND amount>0 AND NOT EXISTS(SELECT 1 FROM subsite_commission_ledger WHERE original_id=sale.id) AS pending
 FROM subsite_commission_ledger sale WHERE ($1::bigint=0 OR subsite_id=$1) AND ($2='' OR source=$2)
 AND ($3::timestamptz IS NULL OR created_at>=$3) AND ($4::timestamptz IS NULL OR created_at<$4)) entries
 WHERE NOT $5::boolean OR pending ORDER BY created_at DESC,id DESC LIMIT 26 OFFSET $6`, filter.Site, filter.Source, filter.Start, filter.End, filter.Frozen, (filter.Page-1)*25)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row service.CommissionEntry
		if err = rows.Scan(&row.ID, &row.Site, &row.Source, &row.Amount, &row.Created, &row.Unlock, &row.Frozen, &row.Request, &row.Operation, &row.Actor, &row.Reason, &row.Mode, &row.Percent, &row.Original, &row.Settlement); err != nil {
			return nil, err
		}
		wallet.Entries = append(wallet.Entries, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(wallet.Entries) > 25 {
		wallet.More = true
		wallet.Entries = wallet.Entries[:25]
	}
	return wallet, tx.Commit()
}

var commissionMoney = regexp.MustCompile(`^-?[0-9]{1,12}(\.[0-9]{1,8})?$`)

func (repo *subsiteRepository) CommissionAction(ctx context.Context, site, actor int64, action service.CommissionAction) (string, error) {
	action.Reason = strings.TrimSpace(action.Reason)
	if actor <= 0 || site <= 0 || len(strings.TrimSpace(action.Operation)) < 8 || len(action.Operation) > 128 || len(action.Reason) > 500 || !commissionMoney.MatchString(action.Amount) {
		return "", service.ErrTeamInvalidInput
	}
	amount, err := decimal.NewFromString(action.Amount)
	if err != nil || amount.IsZero() {
		return "", service.ErrTeamInvalidInput
	}
	owner := actor
	switch action.Source {
	case "admin_adjust":
		if action.Reason == "" {
			return "", service.ErrTeamInvalidInput
		}
		owner = 0
	case "transfer_balance", "redeem_issue":
		if amount.IsNegative() {
			return "", service.ErrTeamInvalidInput
		}
	default:
		return "", service.ErrTeamInvalidInput
	}
	tx, err := repo.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if err = lockWallet(ctx, tx, site, owner); err != nil {
		return "", err
	}
	key := fmt.Sprintf("action:%d:%d:%s", site, actor, action.Operation)
	var code string
	var matches bool
	err = tx.QueryRowContext(ctx, `SELECT l.source=$2 AND l.amount=$3 AND l.reason=$4,COALESCE(r.code,'') FROM subsite_commission_ledger l LEFT JOIN redeem_codes r ON r.id=l.redeem_id WHERE l.idempotency_key=$1`, key, action.Source, amount, action.Reason).Scan(&matches, &code)
	if err == nil {
		if !matches {
			return "", service.ErrUsageBillingRequestConflict
		}
		return code, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var redeem *int64
	if owner != 0 {
		wallet, err := commissionTotals(ctx, tx, site)
		if err != nil {
			return "", err
		}
		if wallet.Available.LessThan(amount) {
			return "", infraerrors.Conflict("COMMISSION_INSUFFICIENT", "Insufficient available commission")
		}
		if action.Source == "transfer_balance" {
			err = subsiteAffected(tx.ExecContext(ctx, `UPDATE users SET balance=balance+$2,updated_at=now() WHERE id=$1 AND deleted_at IS NULL`, actor, amount))
		} else {
			code, err = service.GenerateRedeemCode()
			if err != nil {
				return "", err
			}
			err = tx.QueryRowContext(ctx, `INSERT INTO redeem_codes(code,type,value,status) VALUES($1,'balance',$2,'unused') RETURNING id`, code, amount).Scan(&redeem)
		}
		if err != nil {
			return "", err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO subsite_commission_ledger(subsite_id,source,actor_id,amount,reason,operation_id,idempotency_key,redeem_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, site, action.Source, actor, amount, action.Reason, action.Operation, key, redeem)
	if err != nil {
		return "", err
	}
	return code, tx.Commit()
}
