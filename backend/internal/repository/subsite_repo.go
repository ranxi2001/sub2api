package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type subsiteRepository struct{ db *sql.DB }

func NewSubsiteRepository(db *sql.DB) service.SubsiteRepository { return &subsiteRepository{db: db} }

const subsiteMarkup = `COALESCE((to_jsonb(s)->>'markup_rate')::double precision,0)`
const subsiteDistributable = `CASE WHEN g.upstream_subsite_id IS NULL THEN g.subsite_distributable ELSE g.upstream_subsite_id=sg.subsite_id AND s.rebate_mode='self' END`
const subsitePricingColumns = `g.rate_multiplier,` + subsiteDistributable + `,
 (to_jsonb(g)->>'subsite_min_rate_multiplier')::double precision,
 (to_jsonb(sg)->>'markup_override')::double precision,COALESCE(sg.sell_multiplier,0)`
const subsiteColumns = "s.id,s.owner_user_id,s.status,s.site_name,s.site_subtitle,s.logo_url,s.contact_url,s.footer_text,s.created_at,(s.admin_password_hash <> ''),s.opening_fee_amount,s.opening_fee_status,s.rebate_mode," + subsiteMarkup

func scanSubsite(row interface{ Scan(...any) error }) (*service.Subsite, error) {
	s := &service.Subsite{}
	err := row.Scan(&s.ID, &s.OwnerUserID, &s.Status, &s.SiteName, &s.SiteSubtitle, &s.LogoURL, &s.ContactURL, &s.FooterText, &s.CreatedAt, &s.AdminPasswordSet, &s.OpeningFeeAmount, &s.OpeningFeeStatus, &s.RebateMode, &s.MarkupRate)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrSubsiteForbidden
	}
	return s, err
}
func (r *subsiteRepository) Resolve(ctx context.Context, host string) (*service.Subsite, bool, error) {
	s, err := scanSubsite(r.db.QueryRowContext(ctx, "SELECT "+subsiteColumns+" FROM subsite_domains d JOIN subsites s ON s.id=d.subsite_id WHERE d.domain=$1", host))
	if errors.Is(err, service.ErrSubsiteForbidden) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var status string
	if err = r.db.QueryRowContext(ctx, "SELECT status FROM subsite_domains WHERE domain=$1", host).Scan(&status); err != nil {
		return nil, true, err
	}
	if status != "active" {
		return nil, true, service.ErrSubsiteUnavailable
	}
	return s, true, nil
}

// EmailSite resolves account ownership for background jobs. A requested
// domain is a selector only: the URL always comes from the verified row.
func (r *subsiteRepository) EmailSite(ctx context.Context, userID int64, requested *service.Subsite) (*service.Subsite, error) {
	var siteID int64
	var preferred string
	if requested != nil {
		siteID, preferred = requested.ID, requested.MatchedDomain
	}
	if userID > 0 {
		var owner sql.NullInt64
		if err := r.db.QueryRowContext(ctx, "SELECT subsite_id FROM users WHERE id=$1 AND deleted_at IS NULL", userID).Scan(&owner); err != nil {
			return nil, err
		}
		if requested != nil && (!owner.Valid || owner.Int64 != requested.ID) {
			return nil, service.ErrSubsiteForbidden
		}
		if !owner.Valid {
			return nil, nil
		}
		siteID = owner.Int64
	}
	site := &service.Subsite{ID: siteID, Status: "active"}
	err := r.db.QueryRowContext(ctx, `SELECT s.site_name, d.domain
		FROM subsites s JOIN subsite_domains d ON d.subsite_id=s.id
		WHERE s.id=$1 AND s.status='active' AND d.status='active' AND d.verified_at IS NOT NULL
		  AND ($2='' OR d.domain=$2)
		  AND EXISTS (SELECT 1 FROM settings WHERE key='subsites_enabled' AND value='true')
		ORDER BY d.id LIMIT 1`, siteID, preferred).Scan(&site.SiteName, &site.MatchedDomain)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrSubsiteUnavailable
	}
	if err != nil {
		return nil, err
	}
	return site, nil
}

func (r *subsiteRepository) Get(ctx context.Context, id int64) (*service.Subsite, error) {
	return scanSubsite(r.db.QueryRowContext(ctx, "SELECT "+subsiteColumns+" FROM subsites s WHERE s.id=$1", id))
}
func (r *subsiteRepository) List(ctx context.Context, user int64, admin bool) ([]service.Subsite, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+subsiteColumns+" FROM subsites s WHERE $2 OR s.owner_user_id=$1 ORDER BY s.id DESC LIMIT 200", user, admin)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.Subsite{}
	for rows.Next() {
		s, e := scanSubsite(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}
func (r *subsiteRepository) Create(ctx context.Context, user int64, name string) (*service.Subsite, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		return nil, service.ErrTeamInvalidInput
	}
	var id int64
	err := r.db.QueryRowContext(ctx, `INSERT INTO subsites(owner_user_id,site_name) SELECT id,$2 FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL AND subsite_id IS NULL RETURNING id`, user, name).Scan(&id)
	if teamUniqueViolation(err) {
		return nil, service.ErrTeamInvalidInput
	}
	if err != nil {
		return nil, err
	}
	if _, err := authorizeSubsiteGroups(ctx, r.db, id, nil); err != nil {
		logger.LegacyPrintf("repository.subsite", "authorize default groups failed: subsite=%d err=%v", id, err)
	}
	return r.Get(ctx, id)
}
func (r *subsiteRepository) UserPasswordHash(ctx context.Context, user int64) (string, error) {
	var hash string
	err := r.db.QueryRowContext(ctx, "SELECT COALESCE(password_hash,'') FROM users WHERE id=$1 AND deleted_at IS NULL", user).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", service.ErrSubsiteForbidden
	}
	return hash, err
}

func (r *subsiteRepository) DomainTaken(ctx context.Context, domain string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM subsite_domains WHERE domain=$1)", domain).Scan(&exists)
	return exists, err
}

// CreateOpening records one opening submission atomically: the applicant row
// is locked, the opening fee is deducted from the main-site balance, and the
// subsite plus its optional initial domain are inserted in the same
// transaction. Any failure rolls everything back, so a rejected submission
// never charges the applicant.
func (r *subsiteRepository) CreateOpening(ctx context.Context, user int64, p service.SubsiteOpeningParams) (*service.Subsite, error) {
	if p.Fee < 0 {
		return nil, service.ErrTeamInvalidInput
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var balance float64
	err = tx.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL AND subsite_id IS NULL FOR UPDATE", user).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTeamInvalidInput
	}
	if err != nil {
		return nil, err
	}
	feeStatus := "none"
	var chargedAt any
	if p.Fee > 0 {
		if balance < p.Fee {
			return nil, service.ErrSubsiteInsufficientBalance
		}
		if _, err = tx.ExecContext(ctx, "UPDATE users SET balance=balance-$2,updated_at=now() WHERE id=$1", user, p.Fee); err != nil {
			return nil, err
		}
		feeStatus = "charged"
		chargedAt = time.Now()
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO subsites(owner_user_id,site_name,logo_url,admin_password_hash,opening_fee_amount,opening_fee_status,opening_fee_charged_at) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		user, p.SiteName, p.LogoURL, p.AdminPasswordHash, p.Fee, feeStatus, chargedAt).Scan(&id)
	if teamUniqueViolation(err) {
		return nil, service.ErrTeamInvalidInput
	}
	if err != nil {
		return nil, err
	}
	if _, err := authorizeSubsiteGroups(ctx, tx, id, nil); err != nil {
		return nil, err
	}
	if p.InitialDomain != nil {
		status := "pending"
		if p.InitialDomain.Verified {
			status = "verified"
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO subsite_domains(subsite_id,domain,verification_token,status,domain_kind,verified_at) VALUES($1,$2,$3,$4,$5,CASE WHEN $4='verified' THEN now() END)",
			id, p.InitialDomain.Domain, p.InitialDomain.Token, status, p.InitialDomain.Kind)
		if teamUniqueViolation(err) {
			return nil, service.ErrSubsiteDomainTaken
		}
		if err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return r.Get(ctx, id)
}

func (r *subsiteRepository) UpdateBrand(ctx context.Context, id, user int64, s service.Subsite) error {
	if err := service.ValidateSubsiteBrand(s); err != nil {
		return err
	}
	res, err := r.db.ExecContext(ctx, `UPDATE subsites SET site_name=$3,site_subtitle=$4,logo_url=$5,contact_url=$6,footer_text=$7,updated_at=now() WHERE id=$1 AND owner_user_id=$2 AND status<>'closed'`, id, user, s.SiteName, s.SiteSubtitle, s.LogoURL, s.ContactURL, s.FooterText)
	return subsiteAffected(res, err)
}
func subsiteAffected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return service.ErrSubsiteForbidden
	}
	return nil
}
func (r *subsiteRepository) SetStatus(ctx context.Context, id int64, status string) error {
	switch status {
	case "active", "suspended", "closed":
	default:
		return service.ErrTeamInvalidInput
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var currentStatus, feeStatus string
	var ownerID int64
	var feeAmount float64
	err = tx.QueryRowContext(ctx, "SELECT status,owner_user_id,opening_fee_amount,opening_fee_status FROM subsites WHERE id=$1 AND status<>'closed' FOR UPDATE", id).Scan(&currentStatus, &ownerID, &feeAmount, &feeStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrSubsiteForbidden
	}
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "UPDATE subsites SET status=$2,updated_at=now() WHERE id=$1 AND status<>'closed'", id, status)
	if err = subsiteAffected(res, err); err != nil {
		return err
	}
	if status == "active" {
		_, err = tx.ExecContext(ctx, "UPDATE subsite_domains SET status='active' WHERE subsite_id=$1 AND status='verified'", id)
	}
	if err != nil {
		return err
	}
	// Rejecting a still-pending application (closing it before it was ever
	// activated) refunds the opening fee to the owner's main-site balance in
	// the same transaction and stamps the refund on the subsite row, which
	// doubles as the auditable fee ledger entry.
	if status == "closed" && service.ShouldRefundOpeningFee(currentStatus, feeStatus) {
		if _, err = tx.ExecContext(ctx, "UPDATE users SET balance=balance+$2,updated_at=now() WHERE id=$1", ownerID, feeAmount); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE subsites SET opening_fee_status='refunded',opening_fee_refunded_at=now() WHERE id=$1", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (r *subsiteRepository) Domains(ctx context.Context, id int64) ([]service.SubsiteDomain, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT id,subsite_id,domain,verification_token,status,domain_kind FROM subsite_domains WHERE subsite_id=$1 ORDER BY id LIMIT 20", id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.SubsiteDomain{}
	for rows.Next() {
		var d service.SubsiteDomain
		if err = rows.Scan(&d.ID, &d.SubsiteID, &d.Domain, &d.VerificationToken, &d.Status, &d.Kind); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
func (r *subsiteRepository) AddDomain(ctx context.Context, id, user int64, domain, token string) (*service.SubsiteDomain, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var locked int64
	if err = tx.QueryRowContext(ctx, "SELECT id FROM subsites WHERE id=$1 AND owner_user_id=$2 AND status<>'closed' FOR UPDATE", id, user).Scan(&locked); err != nil {
		return nil, service.ErrSubsiteForbidden
	}
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM subsite_domains WHERE subsite_id=$1", id).Scan(&count); err != nil {
		return nil, err
	}
	if count >= 10 {
		return nil, service.ErrTeamInvalidInput
	}
	d := &service.SubsiteDomain{SubsiteID: id, Domain: domain, VerificationToken: token, Status: "pending"}
	err = tx.QueryRowContext(ctx, "INSERT INTO subsite_domains(subsite_id,domain,verification_token) VALUES($1,$2,$3) RETURNING id", id, domain, token).Scan(&d.ID)
	if teamUniqueViolation(err) {
		return nil, service.ErrTeamInvalidInput
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return d, nil
}
func (r *subsiteRepository) VerifyDomain(ctx context.Context, id, user, domain int64, token string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE subsite_domains d SET status=CASE WHEN s.status='active' THEN 'active' ELSE 'verified' END,verified_at=now() FROM subsites s WHERE d.subsite_id=s.id AND s.id=$1 AND s.owner_user_id=$2 AND s.status<>'closed' AND d.id=$3 AND d.verification_token=$4 AND d.status<>'revoked'`, id, user, domain, token)
	return subsiteAffected(res, err)
}
func (r *subsiteRepository) RevokeDomain(ctx context.Context, id, user, domain int64) error {
	res, err := r.db.ExecContext(ctx, `UPDATE subsite_domains d SET status='revoked' FROM subsites s WHERE d.subsite_id=s.id AND s.id=$1 AND s.owner_user_id=$2 AND d.id=$3`, id, user, domain)
	return subsiteAffected(res, err)
}

const subsiteGroupsQuery = `SELECT g.id,g.name,sg.enabled,sg.display_name,sg.purchase_multiplier,sg.sell_multiplier FROM subsite_groups sg JOIN groups g ON g.id=sg.group_id AND g.deleted_at IS NULL WHERE sg.subsite_id=$1 ORDER BY g.id`

func (r *subsiteRepository) AdminGroups(ctx context.Context, id int64) ([]service.AdminSubsiteGroup, error) {
	rows, err := r.db.QueryContext(ctx, subsiteGroupsQuery, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	groups := []service.AdminSubsiteGroup{}
	for rows.Next() {
		var group service.AdminSubsiteGroup
		if err := rows.Scan(&group.GroupID, &group.GroupName, &group.Enabled, &group.DisplayName, &group.PurchaseMultiplier, &group.SellMultiplier); err != nil { //nolint:staticcheck // SA1019: legacy prices remain populated read-only for existing admin clients; new pricing derives from group rate + markup.
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

func (r *subsiteRepository) AdminOpsOverview(ctx context.Context) (*service.AdminSubsiteOpsOverview, error) {
	result := &service.AdminSubsiteOpsOverview{}
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE status='active'), COUNT(*) FILTER (WHERE status NOT IN ('active','closed')) FROM subsites`).Scan(&result.TotalSites, &result.ActiveSites, &result.PendingSites); err != nil {
		return nil, err
	}
	now := timezone.Now()
	today := timezone.StartOfDay(now)
	sevenDays := today.AddDate(0, 0, -6)
	if err := r.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE l.created_at >= $1),
			COALESCE(SUM(l.actual_cost) FILTER (WHERE l.created_at >= $1), 0),
			COUNT(*),
			COALESCE(SUM(l.actual_cost), 0)
		FROM usage_logs l
		JOIN users u ON u.id=l.user_id
		WHERE u.subsite_id IS NOT NULL AND l.created_at >= $2 AND l.created_at < $3`, today, sevenDays, now).
		Scan(&result.Today.Requests, &result.Today.Amount, &result.Last7Days.Requests, &result.Last7Days.Amount); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *subsiteRepository) PendingCount(ctx context.Context) (int64, error) {
	var count int64
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM subsites WHERE status NOT IN ('active','closed')`).Scan(&count)
	return count, err
}

func (r *subsiteRepository) AdminOpsGroups(ctx context.Context, id int64) ([]service.AdminSubsiteGroupOps, error) {
	now := timezone.Now()
	today := timezone.StartOfDay(now)
	sevenDays := today.AddDate(0, 0, -6)
	rows, err := r.db.QueryContext(ctx, `
		SELECT g.id, g.name, sg.enabled, sg.display_name, sg.purchase_multiplier, sg.sell_multiplier,
			COALESCE(usage.today_requests, 0), COALESCE(usage.today_amount, 0),
			COALESCE(usage.week_requests, 0), COALESCE(usage.week_amount, 0)
		FROM subsite_groups sg
		JOIN groups g ON g.id=sg.group_id AND g.deleted_at IS NULL
		LEFT JOIN LATERAL (
			SELECT COUNT(*) FILTER (WHERE l.created_at >= $2 AND l.created_at < $4) AS today_requests,
				COALESCE(SUM(l.actual_cost) FILTER (WHERE l.created_at >= $2 AND l.created_at < $4), 0) AS today_amount,
				COUNT(*) AS week_requests, COALESCE(SUM(l.actual_cost), 0) AS week_amount
			FROM users u
			JOIN usage_logs l ON l.user_id=u.id AND l.group_id=sg.group_id AND l.created_at >= $3 AND l.created_at < $4
			WHERE u.subsite_id=sg.subsite_id
		) usage ON TRUE
		WHERE sg.subsite_id=$1 AND sg.enabled
		ORDER BY g.id`, id, today, sevenDays, now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []service.AdminSubsiteGroupOps{}
	for rows.Next() {
		var item service.AdminSubsiteGroupOps
		var legacyPurchaseMultiplier, legacySellMultiplier *float64
		if err := rows.Scan(&item.GroupID, &item.GroupName, &item.Enabled, &item.DisplayName, &legacyPurchaseMultiplier, &legacySellMultiplier,
			&item.Today.Requests, &item.Today.Amount, &item.Last7Days.Requests, &item.Last7Days.Amount); err != nil {
			return nil, err
		}
		setLegacyAdminSubsitePrices(&item.AdminSubsiteGroup, legacyPurchaseMultiplier, legacySellMultiplier)
		result = append(result, item)
	}
	return result, rows.Err()
}

// setLegacyAdminSubsitePrices preserves the old admin response fields for existing
// clients. They are read-only compatibility values and are not used for pricing.
func setLegacyAdminSubsitePrices(group *service.AdminSubsiteGroup, purchase, sell *float64) {
	group.PurchaseMultiplier = purchase //nolint:staticcheck // SA1019: required read-only compatibility response for existing admin clients.
	group.SellMultiplier = sell         //nolint:staticcheck // SA1019: required read-only compatibility response for existing admin clients.
}

func (r *subsiteRepository) Groups(ctx context.Context, id int64) ([]service.SubsiteGroup, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT g.id,g.name,sg.enabled,sg.display_name,g.upstream_subsite_id IS NOT NULL,`+subsitePricingColumns+` FROM subsite_groups sg JOIN subsites s ON s.id=sg.subsite_id JOIN groups g ON g.id=sg.group_id AND g.deleted_at IS NULL WHERE sg.subsite_id=$1 ORDER BY g.id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.SubsiteGroup{}
	for rows.Next() {
		var g service.SubsiteGroup
		var group service.Group
		if err = rows.Scan(&g.GroupID, &g.GroupName, &g.Enabled, &g.DisplayName, &g.SelfOperated, &group.RateMultiplier, &group.SubsiteDistributable, &group.SubsiteMinRateMultiplier, &g.MarkupOverride, &g.SellMultiplier); err != nil {
			return nil, err
		}
		group.ID = g.GroupID
		g.PricingGroup = &group
		g.PurchaseMultiplier = service.ComputeSubsiteFloorRate(group.RateMultiplier, group.SubsiteMinRateMultiplier)
		out = append(out, g)
	}
	return out, rows.Err()
}
func (r *subsiteRepository) AuthorizeGroups(ctx context.Context, id int64, all bool, groupIDs []int64) (int64, error) {
	if id <= 0 || all == (len(groupIDs) > 0) {
		return 0, service.ErrTeamInvalidInput
	}
	return authorizeSubsiteGroups(ctx, r.db, id, groupIDs)
}

func authorizeSubsiteGroups(ctx context.Context, exec sqlExecutor, id int64, groupIDs []int64) (int64, error) {
	query := `INSERT INTO subsite_groups (subsite_id, group_id, enabled)
		SELECT s.id, g.id, TRUE FROM subsites s CROSS JOIN groups g
		WHERE s.id = $1 AND s.status <> 'closed' AND g.deleted_at IS NULL AND g.is_exclusive IS NOT TRUE`
	args := []any{id}
	if len(groupIDs) > 0 {
		params := make([]string, len(groupIDs))
		for index, groupID := range groupIDs {
			if groupID <= 0 {
				return 0, service.ErrTeamInvalidInput
			}
			args = append(args, groupID)
			params[index] = fmt.Sprintf("$%d", len(args))
		}
		query += " AND g.id IN (" + strings.Join(params, ",") + ")"
	}
	result, err := exec.ExecContext(ctx, query+" ORDER BY g.id ON CONFLICT (subsite_id, group_id) DO NOTHING", args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (r *subsiteRepository) SetGroup(ctx context.Context, id, user int64, admin bool, g service.SubsiteGroup) error {
	if g.GroupID <= 0 || g.PurchaseMultiplier < 0 || g.SellMultiplier < g.PurchaseMultiplier || g.SellMultiplier > 100 || len([]rune(g.DisplayName)) > 100 {
		return service.ErrTeamInvalidInput
	}
	if admin {
		return service.ErrSubsiteForbidden
	}
	res, err := r.db.ExecContext(ctx, `UPDATE subsite_groups sg SET enabled=$4,display_name=$5,sell_multiplier=$6,markup_override=$7,updated_at=now()
 FROM subsites s,groups g WHERE s.id=sg.subsite_id AND s.id=$1 AND s.owner_user_id=$2 AND sg.group_id=$3 AND s.status='active'
 AND g.id=sg.group_id AND g.deleted_at IS NULL AND g.is_exclusive IS NOT TRUE AND $6>=sg.purchase_multiplier`, id, user, g.GroupID, g.Enabled, g.DisplayName, g.SellMultiplier, g.MarkupOverride)
	return subsiteAffected(res, err)
}

func (r *subsiteRepository) SetMarkupRate(ctx context.Context, subsiteID, ownerID int64, rate float64) error {
	res, err := r.db.ExecContext(ctx, `UPDATE subsites SET markup_rate=$3,updated_at=now()
		WHERE id=$1 AND owner_user_id=$2 AND status='active'`, subsiteID, ownerID, rate)
	return subsiteAffected(res, err)
}

func (r *subsiteRepository) GetUserGroupRate(ctx context.Context, subsiteID, userID, groupID int64) (*float64, error) {
	var rate float64
	err := r.db.QueryRowContext(ctx, `SELECT rate_multiplier FROM subsite_user_group_rates
		WHERE subsite_id=$1 AND user_id=$2 AND group_id=$3`, subsiteID, userID, groupID).Scan(&rate)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rate, nil
}

func (r *subsiteRepository) SetUserGroupRate(ctx context.Context, subsiteID, userID, groupID int64, rate *float64) error {
	if rate == nil {
		_, err := r.db.ExecContext(ctx, `DELETE FROM subsite_user_group_rates
			WHERE subsite_id=$1 AND user_id=$2 AND group_id=$3`, subsiteID, userID, groupID)
		return err
	}
	res, err := r.db.ExecContext(ctx, `INSERT INTO subsite_user_group_rates(subsite_id,user_id,group_id,rate_multiplier)
		SELECT subsite_id,id,$3,$4 FROM users WHERE subsite_id=$1 AND id=$2 AND deleted_at IS NULL
		ON CONFLICT(subsite_id,user_id,group_id) DO UPDATE SET rate_multiplier=excluded.rate_multiplier`, subsiteID, userID, groupID, *rate)
	return subsiteAffected(res, err)
}

func (r *subsiteRepository) Customers(ctx context.Context, id int64, limit, offset int) ([]service.SubsiteCustomer, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := r.db.QueryContext(ctx, "SELECT id,username,email,status,balance,created_at FROM users WHERE subsite_id=$1 AND deleted_at IS NULL ORDER BY id DESC LIMIT $2 OFFSET $3", id, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.SubsiteCustomer{}
	for rows.Next() {
		var u service.SubsiteCustomer
		if err = rows.Scan(&u.ID, &u.Username, &u.Email, &u.Status, &u.Balance, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
func (r *subsiteRepository) SetCustomerStatus(ctx context.Context, id, owner, user int64, status string) error {
	if status != "active" && status != "disabled" {
		return service.ErrTeamInvalidInput
	}
	res, err := r.db.ExecContext(ctx, `UPDATE users u SET status=$4,updated_at=now() FROM subsites s WHERE u.subsite_id=s.id AND s.id=$1 AND s.owner_user_id=$2 AND s.status='active' AND u.id=$3 AND u.role='user' AND u.deleted_at IS NULL`, id, owner, user, status)
	return subsiteAffected(res, err)
}

func (r *userGroupRateRepository) getSubsiteBillingTerms(ctx context.Context, user, group int64) (*service.AgentBillingSnapshot, bool, error) {
	var site sql.NullInt64
	if err := r.db.QueryRowContext(ctx, "SELECT subsite_id FROM users WHERE id=$1 AND deleted_at IS NULL", user).Scan(&site); err != nil {
		return nil, false, err
	}
	if !site.Valid {
		return nil, false, nil
	}
	tenant := service.Subsite{ID: site.Int64}
	pricingGroup := service.Group{ID: group}
	offer := service.SubsiteGroup{GroupID: group, Enabled: true, PricingGroup: &pricingGroup}
	err := r.db.QueryRowContext(ctx, `SELECT s.owner_user_id,`+subsiteMarkup+`,`+subsitePricingColumns+`
 FROM subsites s JOIN subsite_groups sg ON sg.subsite_id=s.id AND sg.group_id=$2 AND sg.enabled
 JOIN groups g ON g.id=sg.group_id AND g.deleted_at IS NULL AND g.status='active'
 JOIN users owner ON owner.id=s.owner_user_id AND owner.status='active' AND owner.deleted_at IS NULL
 WHERE s.id=$1 AND s.status='active' AND (g.upstream_subsite_id IS NULL OR (g.upstream_subsite_id=s.id AND s.rebate_mode='self'))
 AND EXISTS(SELECT 1 FROM settings WHERE key='subsites_enabled' AND value='true')`, site.Int64, group).Scan(
		&tenant.OwnerUserID, &tenant.MarkupRate, &pricingGroup.RateMultiplier, &pricingGroup.SubsiteDistributable,
		&pricingGroup.SubsiteMinRateMultiplier, &offer.MarkupOverride, &offer.SellMultiplier)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, true, service.ErrSubsiteForbidden
	}
	if err != nil {
		return nil, true, fmt.Errorf("subsite pricing: %w", err)
	}
	reader, _ := NewSubsiteRepository(r.db).(service.SubsiteUserGroupRateReader)
	floor, effective, applied, err := service.ResolveSubsiteRates(ctx, &tenant, offer, user, reader)
	if err != nil || !applied {
		return nil, true, err
	}
	return &service.AgentBillingSnapshot{SubsiteID: &tenant.ID, AgentUserID: tenant.OwnerUserID, GroupID: group,
		CustomerRateMultiplier: 1, PurchaseMultiplier: floor, SellMultiplier: effective}, true, nil
}

func (r *subsiteRepository) Ledger(ctx context.Context, id int64) (*service.SubsiteLedger, error) {
	out := &service.SubsiteLedger{Entries: []service.AgentUsageSettlement{}}
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(sum(commission_amount),0),COALESCE(sum(commission_amount) FILTER(WHERE settlement_status='pending'),0),COALESCE(sum(commission_amount) FILTER(WHERE settlement_status='settled'),0) FROM agent_usage_settlements WHERE NOT wallet_managed AND subsite_id=$1`, id).Scan(&out.Totals.Commission, &out.Totals.Pending, &out.Totals.Settled)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id,request_id,user_id,group_id,actual_cost,purchase_multiplier,sell_multiplier,purchase_amount,commission_amount,kind,settlement_status,created_at,settled_at FROM agent_usage_settlements WHERE NOT wallet_managed AND subsite_id=$1 ORDER BY id DESC LIMIT 200`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var v service.AgentUsageSettlement
		if err = rows.Scan(&v.ID, &v.RequestID, &v.UserID, &v.GroupID, &v.ActualCost, &v.PurchaseMultiplier, &v.SellMultiplier, &v.PurchaseAmount, &v.CommissionAmount, &v.Kind, &v.Status, &v.CreatedAt, &v.SettledAt); err != nil {
			return nil, err
		}
		out.Entries = append(out.Entries, v)
	}
	return out, rows.Err()
}
func (r *subsiteRepository) Settle(ctx context.Context, id, actor int64, operation string, start, end time.Time) (*service.AgentSettlementBatch, error) {
	site, err := r.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	// Reuse the existing serialized accounting transaction; selected tenant ID is
	// carried explicitly so an owner's unrelated affiliate income stays separate.
	return (&affiliateRepository{db: r.db}).settleAgentLedgerScope(ctx, site.OwnerUserID, actor, operation, start, end, &id)
}
