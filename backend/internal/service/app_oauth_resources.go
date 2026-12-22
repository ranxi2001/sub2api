package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"
)

// A dot is valid in Bearer tokens, but excluded from custom API keys.
const AppAccessPrefix = "aat."
const AppBrowserPrefix = "abt."

type AppPrincipal struct {
	App            OAuthApp
	Key            *APIKey
	scopes         []string
	grant, binding int64
}

func (p *AppPrincipal) Has(scope string) bool { return slices.Contains(p.scopes, scope) }
func (p *AppPrincipal) Allows(model string) bool {
	return p.Key.Group != nil && (p.Has("models:read") || p.Has("inference:invoke")) && model != "" && (len(p.App.Models) == 0 || slices.Contains(p.App.Models, model)) && p.Key.Group.ModelAllowlist.Allows(model) && !UserGroupDeniesModel(p.Key.DeniedModelsInGroup(), model)
}
func (p *AppPrincipal) Protocol() string {
	if p.Key.Group != nil && p.Key.Group.Platform == PlatformAnthropic {
		return "anthropic_messages"
	}
	return "openai_responses"
}

type appQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *AppOAuthService) principal(ctx context.Context, a OAuthApp, g appGrant, scope string) (*AppPrincipal, error) {
	u, group, err := s.eligible(ctx, a, g.user, scope)
	if err != nil {
		return nil, err
	}
	p := &AppPrincipal{App: a, grant: g.id, scopes: strings.Fields(scope), Key: &APIKey{UserID: g.user, User: u, Group: group, Status: StatusActive}}
	if group != nil {
		p.Key.GroupID = &group.ID
	}
	if p.Has("inference:invoke") || p.Has("channel:read") {
		var locator string
		err = s.db.QueryRowContext(ctx, `SELECT b.id,k.key FROM oauth_app_bindings b JOIN api_keys k ON k.id=b.api_key_id
 WHERE b.grant_id=$1 AND b.retired_at IS NULL AND b.group_id=$2 AND k.group_id=b.group_id AND k.user_id=$3 AND (k.key LIKE 'app:%' OR k.key LIKE 'sk-app.%')
 AND k.deleted_at IS NULL AND k.status IN ('active','quota_exhausted') AND (k.expires_at IS NULL OR k.expires_at>now())`, g.id, a.GroupID, g.user).Scan(&p.binding, &locator)
		if err != nil {
			return nil, bindingDisabled
		}
		k, e := s.keys.getByKeyUncached(ctx, locator)
		if e != nil || k.UserID != g.user || k.GroupID == nil || *k.GroupID != a.GroupID || len(k.ConfiguredGroupIDs()) != 1 || k.TeamID != nil {
			return nil, bindingDisabled
		}
		k, e = s.keys.validateSiteKey(ctx, k)
		if e != nil {
			return nil, bindingDisabled
		}
		p.Key = k
	}
	return p, nil
}

func (s *AppOAuthService) Authenticate(ctx context.Context, token string) (*AppPrincipal, error) {
	return s.authenticateToken(ctx, token, "")
}

// AuthenticateGateway accepts a browser token only on the model gateway.
func (s *AppOAuthService) AuthenticateGateway(ctx context.Context, token, origin string) (*AppPrincipal, error) {
	if !strings.HasPrefix(token, AppBrowserPrefix) {
		return s.Authenticate(ctx, token)
	}
	if origin == "" || origin != os.Getenv("SUB2API_BROWSER_ORIGIN") {
		return nil, AppError("invalid_token")
	}
	return s.authenticateToken(ctx, token, origin)
}

func (s *AppOAuthService) authenticateToken(ctx context.Context, token, origin string) (*AppPrincipal, error) {
	if s == nil || (origin == "" && !strings.HasPrefix(token, AppAccessPrefix)) {
		return nil, AppError("invalid_token")
	}
	// Don't hold a pool connection while user, group and key repositories read.
	var a OAuthApp
	var g appGrant
	var data []byte
	var scope string
	var valid bool
	var session int64
	column := "s.access_hash"
	if origin != "" {
		column = "s.browser_hash"
	}
	err := s.db.QueryRowContext(ctx, `SELECT a.config,g.id,g.user_id,s.scopes,g.revoked_at IS NULL AND g.version=s.grant_version,s.id
 FROM oauth_app_sessions s JOIN oauth_app_grants g ON g.id=s.grant_id JOIN oauth_apps a ON a.id=g.app_id
 WHERE `+column+`=$1 AND s.revoked_at IS NULL AND s.expires_at>now() AND a.site_id=$2`, appDigest(token), appSite(ctx)).Scan(&data, &g.id, &g.user, &scope, &valid, &session)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, AppError("invalid_token")
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	if origin != "" && (origin != appOrigin(a.Launch) || a.ClientID != os.Getenv("SUB2API_BROWSER_CLIENT_ID")) {
		return nil, AppError("invalid_token")
	}
	if a.Status != "active" {
		return nil, AppError("app_disabled")
	}
	if !valid {
		if slices.Contains(strings.Fields(scope), "inference:invoke") {
			var disabled bool
			err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM oauth_app_bindings b
 LEFT JOIN api_keys k ON k.id=b.api_key_id WHERE b.grant_id=$1 AND b.retired_at IS NULL
 AND (k.id IS NULL OR k.deleted_at IS NOT NULL OR k.status='disabled'))`, g.id).Scan(&disabled)
			if err != nil {
				return nil, err
			}
			if disabled {
				return nil, bindingDisabled
			}
		}
		return nil, AppError("invalid_token")
	}
	p, err := s.principal(ctx, a, g, scope)
	if err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE oauth_app_sessions SET last_used_at=now() WHERE id=$1 AND (last_used_at IS NULL OR last_used_at<now()-interval '1 minute')`, session)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (s *AppOAuthService) Resource(ctx context.Context, p *AppPrincipal, issuer string, usage bool, start, end *time.Time) (map[string]any, error) {
	u, g := p.Key.User, p.Key.Group
	out := map[string]any{}
	if !usage {
		out["client_id"], out["status"] = p.App.ClientID, "active"
		if p.Has("profile") {
			out["issuer"], out["sub"], out["name"] = issuer, fmt.Sprintf("u_%d", u.ID), u.Username
		}
		if p.Has("email") {
			out["email"] = u.Email
		}
		if g != nil && appModelAccess(p.scopes) {
			out["gateway_origin"], out["default_model"], out["protocol"] = issuer, p.App.Model, p.Protocol()
		}
		if p.binding != 0 {
			out["binding"] = map[string]any{"id": fmt.Sprintf("b_%d", p.binding), "status": "active", "group_id": g.ID, "key_last4": p.Key.Key[len(p.Key.Key)-4:]}
		}
		return out, nil
	}
	if !p.Has("usage:read") && !p.Has("balance:read") {
		return nil, AppError("insufficient_scope")
	}
	out["currency"], out["billing_mode"] = "USD", "wallet"
	if p.Has("usage:read") {
		var cost string
		var count int64
		err := s.db.QueryRowContext(ctx, `SELECT coalesce(sum(l.actual_cost),0)::text,count(*) FROM usage_logs l JOIN oauth_app_bindings b ON l.api_key_id=b.api_key_id
 WHERE b.grant_id=$1 AND ($2::timestamptz IS NULL OR l.created_at >= $2) AND ($3::timestamptz IS NULL OR l.created_at < $3)`, p.grant, start, end).Scan(&cost, &count)
		if err != nil {
			return nil, err
		}
		out["app_actual_cost"], out["requests"] = cost, count
	}
	if g != nil && g.IsSubscriptionType() {
		out["billing_mode"] = "subscription"
		if p.Has("balance:read") {
			sub, err := s.keys.userSubRepo.GetActiveByUserIDAndGroupID(ctx, u.ID, g.ID)
			if err != nil {
				return nil, groupUnavailable
			}
			out["balance"] = nil
			out["subscription"] = map[string]any{"id": sub.ID, "group_id": g.ID, "starts_at": sub.StartsAt, "expires_at": sub.ExpiresAt, "daily_limit": g.DailyLimitUSD, "weekly_limit": g.WeeklyLimitUSD, "monthly_limit": g.MonthlyLimitUSD}
		}
	} else if p.Has("balance:read") {
		var balance string
		if err := s.db.QueryRowContext(ctx, `SELECT balance::text FROM users WHERE id=$1`, u.ID).Scan(&balance); err != nil {
			return nil, err
		}
		out["balance"] = balance
	}
	return out, nil
}

func (s *AppOAuthService) Launch(ctx context.Context, id string) (map[string]any, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := readApp(ctx, tx, id, false)
	if err != nil {
		return nil, err
	}
	if a.Status != "active" {
		return nil, AppError("app_disabled")
	}
	return map[string]any{"client_id": id, "name": a.Name, "icon": a.Icon, "launch_url": a.Launch, "display_mode": a.Display, "redirect_uris": a.Redirects, "allowed_parent_origins": a.Parents}, nil
}

func (s *AppOAuthService) FrameOrigins(ctx context.Context) []string {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT config->>'launch_url' FROM oauth_apps WHERE config->>'status'='active' AND config->>'display_mode'='iframe'`)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil && appOrigin(raw) != "" {
			out = append(out, appOrigin(raw))
		}
	}
	return out
}

func (s *AppOAuthService) Apps(ctx context.Context, page, size int) ([]map[string]any, int64, error) {
	const filter = ` FROM oauth_apps WHERE site_id=$1 AND deleted_at IS NULL`
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+filter, appSite(ctx)).Scan(&total); err != nil {
		return nil, 0, err
	}
	if size > 0 && page-1 > int(total)/size {
		return []map[string]any{}, total, nil
	}
	rows, err := s.db.QueryContext(ctx, `WITH page AS MATERIALIZED (SELECT id,config`+filter+` ORDER BY id LIMIT NULLIF($2::bigint,0) OFFSET $3)
 SELECT a.config, (SELECT count(*) FROM oauth_app_grants WHERE app_id=a.id AND granted_at IS NOT NULL AND revoked_at IS NULL), stats.*
 FROM page a CROSS JOIN LATERAL (
 SELECT count(*),coalesce(sum(l.actual_cost),0)::text FROM oauth_app_grants g
 JOIN oauth_app_bindings b ON b.grant_id=g.id JOIN usage_logs l ON l.api_key_id=b.api_key_id
 WHERE g.app_id=a.id AND l.created_at >= now()-interval '168 hours') stats ORDER BY a.id`, appSite(ctx), size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []map[string]any{}
	for rows.Next() {
		var raw json.RawMessage
		var grants, count int64
		var cost string
		if err = rows.Scan(&raw, &grants, &count, &cost); err != nil {
			return nil, 0, err
		}
		out = append(out, map[string]any{"app": raw, "grants": grants, "requests": count, "app_actual_cost": cost})
	}
	return out, total, rows.Err()
}

func (s *AppOAuthService) Grants(ctx context.Context, uid int64, client string, page, size int) ([]map[string]any, int64, error) {
	const filter = ` FROM oauth_app_grants g JOIN oauth_apps a ON a.id=g.app_id WHERE a.site_id=$1 AND g.granted_at IS NOT NULL AND g.revoked_at IS NULL
 AND (($2::bigint>0 AND g.user_id=$2) OR ($2=0 AND a.client_id=$3))`
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+filter, appSite(ctx), uid, client).Scan(&total); err != nil {
		return nil, 0, err
	}
	if size > 0 && page-1 > int(total)/size {
		return []map[string]any{}, total, nil
	}
	rows, err := s.db.QueryContext(ctx, `WITH page AS MATERIALIZED (SELECT g.id,g.user_id,g.scopes,g.app_id`+filter+` ORDER BY g.id DESC LIMIT NULLIF($4::bigint,0) OFFSET $5)
 SELECT g.id,g.user_id,a.client_id,a.config->>'name',coalesce(a.config->>'icon',''),g.scopes,k.name,right(k.key,4),
 greatest(k.last_used_at,(SELECT max(last_used_at) FROM oauth_app_sessions WHERE grant_id=g.id)),
 (SELECT coalesce(sum(l.actual_cost),0)::text FROM usage_logs l JOIN oauth_app_bindings h ON h.api_key_id=l.api_key_id WHERE h.grant_id=g.id AND l.created_at >= now()-interval '168 hours')
 FROM page g JOIN oauth_apps a ON a.id=g.app_id LEFT JOIN oauth_app_bindings b ON b.grant_id=g.id AND b.retired_at IS NULL
 LEFT JOIN api_keys k ON k.id=b.api_key_id ORDER BY g.id DESC`, appSite(ctx), uid, client, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []map[string]any{}
	for rows.Next() {
		var id, user int64
		var clientID, name, icon, scope, cost string
		var key, last *string
		var used *time.Time
		if err = rows.Scan(&id, &user, &clientID, &name, &icon, &scope, &key, &last, &used, &cost); err != nil {
			return nil, 0, err
		}
		out = append(out, map[string]any{"id": id, "user_id": user, "client_id": clientID, "name": name, "icon": icon, "scope": scope, "key_name": key, "key_last4": last, "last_used_at": used, "app_actual_cost": cost})
	}
	return out, total, rows.Err()
}

func (s *AppOAuthService) Revoke(ctx context.Context, uid int64, client string, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE oauth_app_grants g SET revoked_at=now(),version=g.version+1 FROM oauth_apps a
 WHERE g.id=$1 AND a.id=g.app_id AND a.site_id=$2 AND (($3::bigint>0 AND g.user_id=$3) OR ($3=0 AND a.client_id=$4))`, id, appSite(ctx), uid, client)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return invalidGrant
	}
	slog.Info("app_oauth_revoke", "grant_id", id, "user_id", uid)
	return nil
}
