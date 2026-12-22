package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/image/webp"
)

type AppOAuthService struct {
	db   *sql.DB
	keys *APIKeyService
}

func NewAppOAuthService(db *sql.DB, keys *APIKeyService) *AppOAuthService {
	return &AppOAuthService{db, keys}
}

type AppError string

func (e AppError) Error() string { return string(e) }

const (
	invalidGrant     AppError = "invalid_grant"
	invalidRequest   AppError = "invalid_request"
	invalidClient    AppError = "invalid_client"
	invalidScope     AppError = "invalid_scope"
	bindingDisabled  AppError = "binding_disabled"
	groupUnavailable AppError = "group_unavailable"
	modelUnavailable AppError = "model_unavailable"
)

func AppFailure(err error) (int, string) {
	var e AppError
	if !errors.As(err, &e) {
		return 500, "server_error"
	}
	switch e {
	case "invalid_token", invalidClient:
		return 401, string(e)
	case "insufficient_scope", "app_disabled", groupUnavailable, modelUnavailable:
		return 403, string(e)
	case bindingDisabled, "key_limit_reached", "client_exists":
		return 409, string(e)
	case "rate_limited":
		return 429, string(e)
	default:
		return 400, string(e)
	}
}

type OAuthApp struct {
	ClientID    string   `json:"client_id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Icon        string   `json:"icon"`
	Launch      string   `json:"launch_url"`
	Redirects   []string `json:"redirect_uris"`
	Parents     []string `json:"allowed_parent_origins"`
	Display     string   `json:"display_mode"`
	Consent     string   `json:"consent_mode"`
	Allowed     []string `json:"allowed_scopes"`
	Required    []string `json:"required_scopes"`
	GroupID     int64    `json:"group_id"`
	Model       string   `json:"default_model"`
	Models      []string `json:"allowed_models"`
	AutoKey     bool     `json:"auto_create_key"`
	Quota       float64  `json:"quota"`
	Status      string   `json:"status"`
	id, version int64
	hash        string
}

var appIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var appScopes = []string{"profile", "email", "balance:read", "usage:read", "models:read", "inference:invoke", "channel:read", "offline_access"}

func ValidAppID(id string) bool { return appIDPattern.MatchString(id) }
func appSite(ctx context.Context) int64 {
	if id := SubsiteIDFromContext(ctx); id != nil {
		return *id
	}
	return 0
}
func appDigest(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func appRandom(prefix string) string {
	var raw [32]byte
	// crypto/rand.Read always fills the buffer or terminates the process.
	_, _ = rand.Read(raw[:])
	return prefix + base64.RawURLEncoding.EncodeToString(raw[:])
}
func subset(values, allowed []string) bool {
	for _, v := range values {
		if !slices.Contains(allowed, v) {
			return false
		}
	}
	return true
}
func appOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "*#\\ \t\r\n") || u.RawQuery != "" || u.ForceQuery {
		return ""
	}
	if u.Opaque != "" {
		return ""
	}
	host := strings.ToLower(u.Host)
	if u.Port() == "443" {
		host = strings.TrimSuffix(host, ":443")
	}
	return "https://" + host
}
func (a *OAuthApp) validate() error {
	if a.Status == "" {
		a.Status = "disabled"
	}
	if a.Consent == "" {
		a.Consent = "confirm"
	}
	if a.Display == "" {
		a.Display = "window"
	}
	if !ValidAppID(a.ClientID) || strings.TrimSpace(a.Name) == "" || len([]rune(a.Name)) > 72 ||
		(a.Status != "active" && a.Status != "disabled") || (a.Display != "iframe" && a.Display != "window") ||
		(a.Consent != "confirm" && a.Consent != "auto") || validateAPIKeyLimit(a.Quota) != nil {
		return invalidRequest
	}
	if !subset(a.Allowed, appScopes) || !subset(a.Required, a.Allowed) {
		return invalidScope
	}
	if !validAppIcon(a.Icon) {
		return invalidRequest
	}
	for i, p := range a.Parents {
		origin := appOrigin(p)
		if p == "" || origin == "" {
			return invalidRequest
		}
		a.Parents[i] = origin
	}
	for _, r := range a.Redirects {
		if appOrigin(r) == "" || a.Display == "iframe" && appOrigin(r) != appOrigin(a.Launch) {
			return invalidRequest
		}
	}
	if a.Status != "active" {
		return nil
	}
	if a.Display == "iframe" && slices.Contains(a.Parents, appOrigin(a.Launch)) {
		return invalidRequest
	}
	if appOrigin(a.Launch) == "" || len(a.Redirects) == 0 || len(a.Allowed) == 0 || a.Display == "iframe" && len(a.Parents) == 0 {
		return invalidRequest
	}
	if slices.Contains(a.Allowed, "channel:read") && (!a.AutoKey || len(a.Models) != 0 || slices.Contains(a.Allowed, "inference:invoke") || slices.Contains(a.Allowed, "models:read")) {
		return invalidScope
	}
	if appModelAccess(a.Allowed) {
		if a.GroupID <= 0 {
			return groupUnavailable
		}
		if requiresAppModel(a.Allowed) && a.Model == "" || len(a.Models) > 0 && !slices.Contains(a.Models, a.Model) {
			return modelUnavailable
		}
		for _, m := range a.Models {
			if m == "" || strings.Contains(m, "*") {
				return modelUnavailable
			}
		}
	}
	return nil
}

const appIconPrefix = "data:image/webp;" + "base64,"
const appIconLimit = 100 * 1024

var appIconNames = strings.Fields("sparkles brain lightbulb cpu bolt beaker mcp fire chat chatBubble mail users user bell inbox globe document book clipboard calendar calculator chart trendingUp edit terminal server database cloud key shield lock monitorPulse grid cube gift trophy home sun moon play")

func validAppIcon(icon string) bool {
	if icon == "" {
		return true
	}
	if data, ok := strings.CutPrefix(icon, appIconPrefix); ok {
		if len(data) > base64.StdEncoding.EncodedLen(appIconLimit) {
			return false
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(data)
		if err != nil || len(raw) > appIconLimit {
			return false
		}
		cfg, err := webp.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width > 256 || cfg.Height > 256 {
			return false
		}
		_, err = webp.Decode(bytes.NewReader(raw))
		return err == nil
	}
	if len(icon) > 2048 || strings.ContainsAny(icon, "\\\r\n\t ") {
		return false
	}
	if strings.HasPrefix(icon, "builtin:") {
		parts := strings.Split(icon, ":")
		return len(parts) == 3 && slices.Contains(appIconNames, parts[1]) && slices.Contains([]string{"#0f766e", "#2563eb", "#7c3aed", "#db2777", "#ea580c", "#475569"}, parts[2])
	}
	u, err := url.Parse(icon)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.Contains(icon, "#")
}

func sameAppAuthorization(a, b OAuthApp) bool {
	// The editor converts null lists to empty arrays. Both mean no entries.
	for _, app := range []*OAuthApp{&a, &b} {
		app.Name, app.Description, app.Model = "", "", ""
		app.Icon, app.id, app.version, app.hash = "", 0, 0, ""
		for _, list := range []*[]string{&app.Redirects, &app.Parents, &app.Models, &app.Allowed, &app.Required} {
			if len(*list) == 0 {
				*list = nil
			}
		}
	}
	return reflect.DeepEqual(a, b)
}

func readApp(ctx context.Context, tx appQuery, id string, edit bool) (OAuthApp, error) {
	var a OAuthApp
	var raw []byte
	lock := ""
	if _, ok := tx.(*sql.Tx); ok {
		lock = " FOR SHARE"
	}
	if edit {
		lock = " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, `SELECT id,config,version,secret_hash FROM oauth_apps WHERE site_id=$1 AND client_id=$2 AND deleted_at IS NULL`+lock, appSite(ctx), id).Scan(&a.id, &raw, &a.version, &a.hash)
	if errors.Is(err, sql.ErrNoRows) {
		return a, invalidClient
	}
	if err != nil {
		return a, err
	}
	err = json.Unmarshal(raw, &a)
	return a, err
}

func (s *AppOAuthService) Save(ctx context.Context, id, action string, a OAuthApp) (string, error) {
	if action == "icon" {
		if !validAppIcon(a.Icon) {
			return "", invalidRequest
		}
		// A stale editor must never replace concurrent changes to consent or billing.
		var updated int64
		err := s.db.QueryRowContext(ctx, `UPDATE oauth_apps SET config=jsonb_set(config,'{icon}',to_jsonb($1::text)),updated_at=now()
 WHERE site_id=$2 AND client_id=$3 AND deleted_at IS NULL RETURNING id`, a.Icon, appSite(ctx), id).Scan(&updated)
		if errors.Is(err, sql.ErrNoRows) {
			return "", invalidClient
		}
		return "", err
	}
	if action == "create" || action == "update" {
		if err := a.validate(); err != nil {
			return "", err
		}
		if a.Status == "active" && a.GroupID > 0 {
			g, e := s.keys.groupRepo.GetByID(ctx, a.GroupID)
			if e != nil || !g.IsActive() {
				return "", groupUnavailable
			}
			if requiresAppModel(a.Allowed) && (!g.ModelAllowlist.Allows(a.Model) || !s.availableModel(ctx, g, a.Model)) {
				return "", modelUnavailable
			}
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	secret := ""
	if action == "create" || action == "rotate" {
		secret = appRandom("acs_")
	}
	var old OAuthApp
	if action != "create" {
		old, err = readApp(ctx, tx, id, true)
		if err != nil {
			return "", err
		}
		if action == "rotate" {
			a = old
		}
		if action == "delete" {
			a = old
			a.Status = "disabled"
		}
		if a.ClientID != id {
			return "", invalidRequest
		}
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	switch action {
	case "create":
		err = tx.QueryRowContext(ctx, `INSERT INTO oauth_apps(site_id,client_id,config,secret_hash) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING id`, appSite(ctx), a.ClientID, string(raw), appDigest(secret)).Scan(&a.id)
		if errors.Is(err, sql.ErrNoRows) {
			return "", AppError("client_exists")
		}
	case "rotate":
		_, err = tx.ExecContext(ctx, `UPDATE oauth_apps SET secret_hash=$2,updated_at=now() WHERE id=$1`, old.id, appDigest(secret))
	case "update", "delete":
		keepAuthorization := action == "update" && sameAppAuthorization(old, a)
		if !keepAuthorization {
			// Invalidate consent only when authorization or billing terms change.
			_, err = tx.ExecContext(ctx, `UPDATE oauth_app_grants SET version=version+1,revoked_at=now() WHERE app_id=$1`, old.id)
			if err != nil {
				return "", err
			}
		}
		if !keepAuthorization && (old.GroupID != a.GroupID || action == "delete") {
			_, err = tx.ExecContext(ctx, `UPDATE oauth_app_bindings SET retired_at=now() WHERE retired_at IS NULL AND grant_id IN (SELECT id FROM oauth_app_grants WHERE app_id=$1)`, old.id)
			if err != nil {
				return "", err
			}
		}
		if action == "delete" {
			_, err = tx.ExecContext(ctx, `UPDATE oauth_apps SET deleted_at=now(),config=$2,secret_hash='',version=version+1,updated_at=now() WHERE id=$1`, old.id, string(raw))
		} else if keepAuthorization {
			_, err = tx.ExecContext(ctx, `UPDATE oauth_apps SET config=$2,updated_at=now() WHERE id=$1`, old.id, string(raw))
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE oauth_apps SET config=$2,version=version+1,updated_at=now() WHERE id=$1`, old.id, string(raw))
		}
	default:
		return "", invalidRequest
	}
	if err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	slog.Info("app_oauth_config", "action", action, "client_id", a.ClientID)
	return secret, nil
}

type AppRequest struct {
	ClientID  string `json:"client_id"`
	Response  string `json:"response_type"`
	Redirect  string `json:"redirect_uri"`
	Scope     string `json:"scope"`
	State     string `json:"state"`
	Challenge string `json:"code_challenge"`
	Method    string `json:"code_challenge_method"`
}

func (r AppRequest) validate(a OAuthApp) error {
	if a.Status != "active" {
		return AppError("app_disabled")
	}
	if r.Response != "code" || r.Method != "S256" || len(r.State) == 0 || len(r.State) > 1024 || !slices.Contains(a.Redirects, r.Redirect) {
		return invalidRequest
	}
	if b, e := base64.RawURLEncoding.Strict().DecodeString(r.Challenge); e != nil || len(b) != 32 || len(r.Challenge) != 43 {
		return invalidRequest
	}
	scopes := strings.Fields(r.Scope)
	if len(scopes) == 0 || !subset(scopes, a.Allowed) || !subset(a.Required, scopes) {
		return invalidScope
	}
	return nil
}

type appGrant struct {
	id, user, version int64
	scopes            string
	granted, revoked  sql.NullTime
}

func (s *AppOAuthService) availableModel(ctx context.Context, group *Group, model string) bool {
	if s.keys.groupRouter == nil || model == "" {
		return true
	}
	result, err := s.keys.groupRouter.ProbeAPIKeyGroup(ctx, group, model, "token")
	return err == nil && result.Available
}

func appModelAccess(scopes []string) bool {
	return slices.Contains(scopes, "channel:read") || requiresAppModel(scopes)
}

func requiresAppModel(scopes []string) bool {
	return slices.Contains(scopes, "inference:invoke") || slices.Contains(scopes, "models:read")
}

func (s *AppOAuthService) eligible(ctx context.Context, a OAuthApp, uid int64, scope string) (*User, *Group, error) {
	u, err := s.keys.userRepo.GetByID(ctx, uid)
	if err != nil || !u.IsActive() || !int64PointerEqual(u.SubsiteID, SubsiteIDFromContext(ctx)) {
		return nil, nil, invalidGrant
	}
	scopes := strings.Fields(scope)
	modelAccess := appModelAccess(scopes)
	billingAccess := slices.Contains(scopes, "balance:read") || slices.Contains(scopes, "usage:read")
	if !modelAccess && (!billingAccess || a.GroupID <= 0) {
		return u, nil, nil
	}
	g, err := s.keys.groupRepo.GetByID(ctx, a.GroupID)
	if err != nil || !g.IsActive() || !s.keys.canUserBindGroup(ctx, u, g) {
		return nil, nil, groupUnavailable
	}
	if !requiresAppModel(scopes) {
		return u, g, nil
	}
	denied, err := s.keys.GetUserGroupDeniedModels(ctx, uid)
	if err != nil {
		return nil, nil, err
	}
	u.UserGroupDeniedModels = denied[g.ID]
	if !g.ModelAllowlist.Allows(a.Model) || UserGroupDeniesModel(denied[g.ID], a.Model) {
		return nil, nil, modelUnavailable
	}
	return u, g, nil
}
func (s *AppOAuthService) Preview(ctx context.Context, uid int64, r AppRequest) (map[string]any, error) {
	a, err := readApp(ctx, s.db, r.ClientID, false)
	if err != nil {
		return nil, err
	}
	if err = r.validate(a); err != nil {
		return nil, err
	}
	_, group, err := s.eligible(ctx, a, uid, r.Scope)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if locked, e := readApp(ctx, tx, r.ClientID, false); e != nil || locked.id != a.id || locked.version != a.version {
		return nil, invalidGrant
	}
	var g appGrant
	err = tx.QueryRowContext(ctx, `INSERT INTO oauth_app_grants(app_id,user_id) VALUES($1,$2)
 ON CONFLICT(app_id,user_id) DO UPDATE SET user_id=excluded.user_id
 RETURNING id,version,scopes,granted_at,revoked_at`, a.id, uid).Scan(&g.id, &g.version, &g.scopes, &g.granted, &g.revoked)
	if err != nil {
		return nil, err
	}
	requested := strings.Fields(r.Scope)
	confirm := g.revoked.Valid || (!g.granted.Valid && (a.Consent != "auto" || slices.Contains(requested, "channel:read"))) ||
		(g.granted.Valid && !subset(requested, strings.Fields(g.scopes)))
	request := appRandom("ar_")
	// Bounded reclamation, shared by replicas without a dedicated scheduler.
	if _, err = tx.ExecContext(ctx, `DELETE FROM oauth_app_codes WHERE digest IN
 (SELECT digest FROM oauth_app_codes WHERE expires_at<now() LIMIT 32 FOR UPDATE SKIP LOCKED)`); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM oauth_app_sessions WHERE id IN
 (SELECT id FROM oauth_app_sessions WHERE deadline<now() LIMIT 32 FOR UPDATE SKIP LOCKED)`); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(r)
	_, err = tx.ExecContext(ctx, `INSERT INTO oauth_app_codes(digest,grant_id,grant_version,app_version,request,expires_at)
 VALUES($1,$2,$3,$4,$5,now()+interval '5 minutes')`, appDigest(request), g.id, g.version, a.version, string(raw))
	if err != nil {
		return nil, err
	}
	mode := "wallet"
	if group != nil && group.IsSubscriptionType() {
		mode = "subscription"
	}
	return map[string]any{"request_id": request, "name": a.Name, "icon": a.Icon, "description": a.Description, "client_id": a.ClientID, "scope": r.Scope, "quota": a.Quota, "billing_mode": mode, "group_id": a.GroupID, "default_model": a.Model, "needs_confirmation": confirm}, tx.Commit()
}

func consumeAppRequest(ctx context.Context, tx *sql.Tx, raw string, approved bool) (AppRequest, appGrant, int64, error) {
	var r AppRequest
	var g appGrant
	var data []byte
	var version int64
	err := tx.QueryRowContext(ctx, `DELETE FROM oauth_app_codes c USING oauth_app_grants g,oauth_apps a
 WHERE c.digest=$1 AND c.approved=$2 AND c.expires_at>clock_timestamp() AND c.grant_id=g.id
 AND g.version=c.grant_version AND a.id=g.app_id AND a.site_id=$3 AND a.version=c.app_version
 RETURNING c.request,g.id,g.user_id,g.version,c.app_version`, appDigest(raw), approved, appSite(ctx)).Scan(&data, &g.id, &g.user, &g.version, &version)
	if errors.Is(err, sql.ErrNoRows) {
		err = invalidGrant
	}
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	return r, g, version, err
}
func (s *AppOAuthService) Decision(ctx context.Context, uid int64, request string, approved bool) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	r, g, version, err := consumeAppRequest(ctx, tx, request, false)
	if err != nil || uid != g.user {
		return "", invalidGrant
	}
	a, err := readApp(ctx, tx, r.ClientID, false)
	if err != nil || a.version != version || r.validate(a) != nil {
		return "", invalidGrant
	}
	q := url.Values{"state": {r.State}}
	if !approved {
		q.Set("error", "access_denied")
	} else {
		code := appRandom("ac_")
		data, _ := json.Marshal(r)
		_, err = tx.ExecContext(ctx, `INSERT INTO oauth_app_codes(digest,grant_id,grant_version,app_version,request,expires_at,approved)
 VALUES($1,$2,$3,$4,$5,now()+interval '60 seconds',true)`, appDigest(code), g.id, g.version, version, string(data))
		if err != nil {
			return "", err
		}
		q.Set("code", code)
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	slog.Info("app_oauth_decision", "grant_id", g.id, "approved", approved)
	return r.Redirect + "?" + q.Encode(), nil
}

func (s *AppOAuthService) bind(ctx context.Context, tx *sql.Tx, a OAuthApp, g appGrant, channel bool) error {
	prefix := "app:"
	if channel {
		prefix = "sk-app."
	}
	var id int64
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT b.api_key_id,coalesce(k.deleted_at IS NULL AND k.status IN ('active','quota_exhausted') AND k.group_id=b.group_id
 AND (k.expires_at IS NULL OR k.expires_at>now()) AND k.user_id=$2 AND k.key LIKE $4 AND b.group_id=$3,false)
 FROM oauth_app_bindings b LEFT JOIN api_keys k ON k.id=b.api_key_id WHERE b.grant_id=$1 AND b.retired_at IS NULL`, g.id, g.user, a.GroupID, prefix+"%").Scan(&id, &active)
	if err == nil && active {
		_, err = tx.ExecContext(ctx, `UPDATE api_keys SET quota=$2,status=CASE WHEN status='quota_exhausted' AND ($2=0 OR quota_used<$2) THEN 'active' ELSE status END,updated_at=now() WHERE id=$1 AND quota<>$2`, id, a.Quota)
		return err
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !a.AutoKey || id != 0 && !g.revoked.Valid && (slices.Contains(strings.Fields(g.scopes), "channel:read") || slices.Contains(strings.Fields(g.scopes), "inference:invoke")) {
		return bindingDisabled
	}
	if id != 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE oauth_app_bindings SET retired_at=now() WHERE grant_id=$1 AND retired_at IS NULL`, g.id); err != nil {
			return err
		}
	}
	if err = s.keys.checkAPIKeyCreateLimitsWithCount(ctx, g.user, func() (int64, error) {
		var count int64
		e := tx.QueryRowContext(ctx, `SELECT count(*) FROM api_keys WHERE user_id=$1 AND deleted_at IS NULL`, g.user).Scan(&count)
		return count, e
	}); err != nil {
		if errors.Is(err, ErrAPIKeyCountExceeded) {
			return AppError("key_limit_reached")
		}
		if errors.Is(err, ErrAPIKeyCreateLimited) {
			return AppError("rate_limited")
		}
		return err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name,group_id,quota,status,quota_used) VALUES($1,$2,$3,$4,$5,'active',
 coalesce((SELECT k.quota_used FROM oauth_app_bindings b JOIN api_keys k ON k.id=b.api_key_id WHERE b.grant_id=$6 ORDER BY b.id DESC LIMIT 1),0)) RETURNING id`,
		g.user, appRandom(prefix), fmt.Sprintf("%s-%d", a.Name, g.user), a.GroupID, a.Quota, g.id).Scan(&id)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO oauth_app_bindings(grant_id,api_key_id,group_id) VALUES($1,$2,$3)`, g.id, id, a.GroupID)
	if err == nil {
		slog.Info("app_oauth_binding", "grant_id", g.id, "key_id", id)
	}
	return err
}

// Repository reads and scheduler probes need their own pool connection. Run them
// before opening the transaction; the locked exchange checks the snapshot again.
func (s *AppOAuthService) checkExchange(ctx context.Context, a OAuthApp, f url.Values) error {
	if a.Status != "active" {
		return invalidGrant
	}
	var g appGrant
	var scope string
	switch f.Get("grant_type") {
	case "authorization_code":
		verifier := f.Get("code_verifier")
		if !validMCPCodeVerifier(verifier) {
			return invalidGrant
		}
		err := s.db.QueryRowContext(ctx, `SELECT g.user_id,c.request->>'scope'
 FROM oauth_app_codes c JOIN oauth_app_grants g ON g.id=c.grant_id
 WHERE c.digest=$1 AND c.approved AND c.expires_at>now() AND g.app_id=$2 AND c.app_version=$3
 AND g.version=c.grant_version AND c.request->>'redirect_uri'=$4 AND c.request->>'code_challenge'=$5`,
			appDigest(f.Get("code")), a.id, a.version, f.Get("redirect_uri"), appDigest(verifier)).Scan(&g.user, &scope)
		if err != nil {
			return invalidGrant
		}
		if f.Get("scope") != "" && f.Get("scope") != scope {
			return invalidScope
		}
		_, group, err := s.eligible(ctx, a, g.user, scope)
		if err != nil {
			return err
		}
		scopes := strings.Fields(scope)
		if group != nil && requiresAppModel(scopes) && !s.availableModel(ctx, group, a.Model) {
			return modelUnavailable
		}
		return nil
	case "refresh_token":
		err := s.db.QueryRowContext(ctx, `SELECT g.id,g.user_id,s.scopes FROM oauth_app_sessions s JOIN oauth_app_grants g ON g.id=s.grant_id
 WHERE s.refresh_hash=$1 AND g.app_id=$2 AND s.deadline>now() AND s.revoked_at IS NULL AND g.revoked_at IS NULL AND g.version=s.grant_version`,
			appDigest(f.Get("refresh_token")), a.id).Scan(&g.id, &g.user, &scope)
		if err != nil {
			return invalidGrant
		}
		_, err = s.principal(ctx, a, g, scope)
		return err
	default:
		return AppError("unsupported_grant_type")
	}
}

func (s *AppOAuthService) Token(ctx context.Context, client, secret string, f url.Values, revoke bool) (map[string]any, error) {
	a, err := readApp(ctx, s.db, client, false)
	if err != nil || subtle.ConstantTimeCompare([]byte(appDigest(secret)), []byte(a.hash)) != 1 {
		return nil, invalidClient
	}
	if !revoke {
		if err = s.checkExchange(ctx, a, f); err != nil {
			return nil, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	locked, err := readApp(ctx, tx, client, false)
	if err != nil || locked.id != a.id || locked.hash != a.hash {
		return nil, invalidClient
	}
	if locked.version != a.version {
		return nil, invalidGrant
	}
	if revoke {
		_, err = tx.ExecContext(ctx, `UPDATE oauth_app_sessions SET revoked_at=now() WHERE (access_hash=$1 OR refresh_hash=$1) AND grant_id IN (SELECT id FROM oauth_app_grants WHERE app_id=$2)`, appDigest(f.Get("token")), a.id)
		if err != nil {
			return nil, err
		}
		slog.Info("app_oauth_logout", "client_id", client)
		return map[string]any{}, tx.Commit()
	}
	var g appGrant
	var scope string
	var session int64
	switch f.Get("grant_type") {
	case "authorization_code":
		r, grant, v, e := consumeAppRequest(ctx, tx, f.Get("code"), true)
		verifier := f.Get("code_verifier")
		if e != nil || v != a.version || r.ClientID != client || r.Redirect != f.Get("redirect_uri") || !validMCPCodeVerifier(verifier) || appDigest(verifier) != r.Challenge {
			return nil, invalidGrant
		}
		g, scope = grant, r.Scope
		// Serialize all first-time app allocations for a user before counting keys.
		var uid int64
		if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR UPDATE`, g.user).Scan(&uid); err != nil {
			return nil, invalidGrant
		}
		err = tx.QueryRowContext(ctx, `SELECT scopes,revoked_at FROM oauth_app_grants WHERE id=$1 AND version=$2 AND app_id=$3 FOR UPDATE`, g.id, g.version, a.id).Scan(&g.scopes, &g.revoked)
		if err != nil {
			return nil, invalidGrant
		}
		scopes := strings.Fields(scope)
		channel := slices.Contains(scopes, "channel:read")
		if channel || slices.Contains(scopes, "inference:invoke") {
			if err = s.bind(ctx, tx, a, g, channel); err != nil {
				return nil, err
			}
		}
		if !g.revoked.Valid {
			scopes = append(scopes, strings.Fields(g.scopes)...)
		}
		slices.Sort(scopes)
		_, err = tx.ExecContext(ctx, `UPDATE oauth_app_grants SET granted_at=now(),revoked_at=NULL,scopes=$2 WHERE id=$1`, g.id, strings.Join(slices.Compact(scopes), " "))
		if err != nil {
			return nil, err
		}
	case "refresh_token":
		err = tx.QueryRowContext(ctx, `SELECT s.id,s.scopes,g.id,g.version,g.user_id FROM oauth_app_sessions s JOIN oauth_app_grants g ON g.id=s.grant_id
 WHERE s.refresh_hash=$1 AND g.app_id=$2 AND s.deadline>clock_timestamp() AND s.revoked_at IS NULL AND g.revoked_at IS NULL AND g.version=s.grant_version FOR UPDATE OF s,g`, appDigest(f.Get("refresh_token")), a.id).Scan(&session, &scope, &g.id, &g.version, &g.user)
		if err != nil {
			return nil, invalidGrant
		}
	default:
		return nil, AppError("unsupported_grant_type")
	}
	if f.Get("scope") != "" && f.Get("scope") != scope {
		return nil, invalidScope
	}
	access := appRandom(AppAccessPrefix)
	out := map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": 900, "scope": scope}
	var browserHash any
	if origin := f.Get("browser_origin"); origin != "" {
		if origin != appOrigin(locked.Launch) || origin != os.Getenv("SUB2API_BROWSER_ORIGIN") || client != os.Getenv("SUB2API_BROWSER_CLIENT_ID") {
			return nil, invalidClient
		}
		if !subset([]string{"models:read", "inference:invoke"}, strings.Fields(scope)) {
			return nil, invalidScope
		}
		browser := appRandom(AppBrowserPrefix)
		out["browser_token"] = browser
		browserHash = appDigest(browser)
	}
	var refresh any
	if slices.Contains(strings.Fields(scope), "offline_access") {
		token := appRandom("art_")
		out["refresh_token"] = token
		refresh = appDigest(token)
	}
	if session == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO oauth_app_sessions(grant_id,grant_version,scopes,access_hash,refresh_hash,expires_at,deadline,browser_hash)
 VALUES($1,$2,$3,$4,$5,now()+interval '15 minutes',now()+interval '30 days',$6)`, g.id, g.version, scope, appDigest(access), refresh, browserHash)
	} else {
		var ttl int
		err = tx.QueryRowContext(ctx, `UPDATE oauth_app_sessions SET access_hash=$2,refresh_hash=$3,browser_hash=$4,expires_at=least(deadline,now()+interval '15 minutes') WHERE id=$1 RETURNING floor(extract(epoch FROM expires_at-now()))::int`, session, appDigest(access), refresh, browserHash).Scan(&ttl)
		out["expires_in"] = ttl
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	slog.Info("app_oauth_exchange", "grant_id", g.id, "refresh", session != 0)
	return out, nil
}
