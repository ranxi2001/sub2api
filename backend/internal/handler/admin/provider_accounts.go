package admin

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const maxProviderAccountsPerRequest = 100

func validProviderAccountPlatform(platform string) bool {
	return domain.IsConcretePlatform(platform) || platform == service.PlatformGateway
}

// SetProviderAccounts supplies provider membership storage.
func (h *AccountHandler) SetProviderAccounts(repo service.ProviderAccountRepository) {
	h.providerAccounts = repo
}

func (h *AccountHandler) providerAccountsReady(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	if _, observer := service.ObserverGroupIDs(ctx); observer || adminaccess.RestrictedFromContext(ctx) != nil {
		response.Forbidden(c, "Provider accounts require an unrestricted administrator")
		return false
	}
	if h.providerAccounts == nil || h.providerCatalog == nil || h.concurrencyService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Provider accounts unavailable")
		return false
	}
	return true
}

type providerUsage struct {
	ProviderID int64 `json:"provider_id"`
	// InUse is nil when the counter could not be read; zero means idle.
	InUse    *int                     `json:"in_use"`
	Accounts []service.ProviderMember `json:"accounts"`
	Metrics  service.ProviderMetrics  `json:"metrics"`
}

// ProviderUsage lists the accounts and live concurrency of the given providers.
// The provider page polls it, so it never contacts an upstream.
func (h *AccountHandler) ProviderUsage(c *gin.Context) {
	if !h.providerAccountsReady(c) {
		return
	}
	ids := []int64{}
	for _, raw := range strings.Split(c.Query("ids"), ",") {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 || len(ids) == 100 {
			response.ErrorFrom(c, service.ErrMatureProviderValidation)
			return
		}
		ids = append(ids, id)
	}
	ctx := c.Request.Context()
	members, err := h.providerAccounts.ListProviderMembers(ctx, ids)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	accountIDs := make([]int64, len(members))
	for i, m := range members {
		accountIDs[i] = m.AccountID
	}
	accountLoads, accountErr := h.concurrencyService.GetAccountConcurrencyBatch(ctx, accountIDs)
	providerLoads, providerErr := h.concurrencyService.ProviderLoads(ctx, ids)
	if err := errors.Join(accountErr, providerErr); err != nil {
		slog.Warn("provider_usage_load_failed", "error", err)
	}
	items := make([]providerUsage, len(ids))
	index := make(map[int64]*providerUsage, len(ids))
	for i, id := range ids {
		items[i] = providerUsage{ProviderID: id, Accounts: []service.ProviderMember{}}
		index[id] = &items[i]
	}
	for _, m := range members {
		m.InUse = accountLoads[m.AccountID]
		u := index[m.ProviderID]
		u.Accounts = append(u.Accounts, m)
	}
	for i := range items {
		observations := make([]*service.ProviderKeyObservation, 0, len(items[i].Accounts))
		sum := 0
		for j := range items[i].Accounts {
			member := &items[i].Accounts[j]
			sum += member.InUse
			if member.Observation != nil {
				member.Observation.Rate = member.Observation.EffectiveRateAt(time.Now())
			}
			observations = append(observations, member.Observation)
		}
		items[i].Metrics, _ = service.AggregateProviderKeyObservations(observations)
		if accountErr == nil && providerErr == nil {
			// Unlimited accounts hold only a provider slot; providers without a
			// limit hold only account slots. The larger count is the real one.
			used := max(sum, providerLoads[items[i].ProviderID])
			items[i].InUse = &used
		}
	}
	response.Success(c, gin.H{"items": items})
}

type addProviderAccountsRequest struct {
	Platform    string                   `json:"platform"`
	GroupIDs    []int64                  `json:"group_ids"`
	Concurrency int                      `json:"concurrency"`
	Items       []addProviderAccountItem `json:"items"`
}

type addProviderAccountItem struct {
	Name                    string   `json:"name"`
	KeyID                   string   `json:"key_id"`
	APIKey                  string   `json:"api_key"`
	Concurrency             int      `json:"concurrency"`
	Platform                string   `json:"platform"`
	GroupIDs                *[]int64 `json:"group_ids"`
	RemoteGroup             string   `json:"remote_group"`
	RemoteRate              *float64 `json:"remote_rate"`
	ConfirmMixedChannelRisk bool     `json:"confirm_mixed_channel_risk"`
}

// Each row succeeds or fails on its own, so one bad key does not discard the
// rest of a long list. The response never repeats a submitted key.
type providerAccountResult struct {
	Index     int    `json:"index"`
	Status    string `json:"status"` // created, linked, member or failed
	AccountID int64  `json:"account_id,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty"`
}

func (r *addProviderAccountsRequest) validate() error {
	if r.Platform != "" && !validProviderAccountPlatform(r.Platform) || len(r.Items) == 0 ||
		len(r.Items) > maxProviderAccountsPerRequest || len(r.GroupIDs) > 200 || r.Concurrency < 0 || r.Concurrency > 1000000 {
		return service.ErrMatureProviderValidation
	}
	return nil
}

func (x *addProviderAccountItem) prepare(defaultPlatform string) error {
	x.Name, x.APIKey, x.RemoteGroup = strings.TrimSpace(x.Name), strings.TrimSpace(x.APIKey), strings.TrimSpace(x.RemoteGroup)
	if x.Platform == "" {
		x.Platform = defaultPlatform
	}
	if !validProviderAccountPlatform(x.Platform) || x.Name == "" || utf8.RuneCountInString(x.Name) > 100 ||
		x.Concurrency < 0 || x.Concurrency > 1000000 || (x.KeyID == "") == (x.APIKey == "") ||
		x.KeyID != "" && !validProviderKeyID(x.KeyID) || len(x.APIKey) > 4096 || strings.ContainsAny(x.APIKey, "\r\n\x00") ||
		x.GroupIDs != nil && len(*x.GroupIDs) > 200 || utf8.RuneCountInString(x.RemoteGroup) > 128 ||
		x.RemoteRate != nil && (math.IsNaN(*x.RemoteRate) || math.IsInf(*x.RemoteRate, 0) || *x.RemoteRate < 0 || *x.RemoteRate > 1e9) {
		return service.ErrMatureProviderValidation
	}
	return nil
}

func (h *AccountHandler) AddProviderAccounts(c *gin.Context) {
	if !h.providerAccountsReady(c) {
		return
	}
	var req addProviderAccountsRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 || c.ShouldBindJSON(&req) != nil || req.validate() != nil {
		response.ErrorFrom(c, service.ErrMatureProviderValidation)
		return
	}
	middleware.SetAuditAction(c, "admin.provider.add_accounts")
	middleware.SetAuditExtra(c, map[string]any{"provider_id": id, "count": len(req.Items)})
	payload := struct {
		ProviderID int64
		addProviderAccountsRequest
	}{id, req}
	executeAdminIdempotentJSONWithTimeout(c, "admin.providers.add_accounts", payload, service.DefaultWriteIdempotencyTTL(), 2*time.Minute, func(ctx context.Context) (any, error) {
		results, err := h.addProviderAccounts(ctx, id, req)
		if err != nil {
			return nil, err
		}
		h.concurrencyService.ReloadProviderLimits(ctx)
		return gin.H{"items": results}, nil
	})
}

func (h *AccountHandler) addProviderAccounts(ctx context.Context, id int64, req addProviderAccountsRequest) ([]providerAccountResult, error) {
	catalog, err := h.providerCatalog.channelService.MatureProviderRepository()
	if err != nil {
		return nil, err
	}
	provider, err := catalog.GetMatureProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	base, err := service.ProviderSiteRoot(provider.BaseURL)
	if err != nil {
		return nil, service.ErrMatureProviderValidation
	}
	results := make([]providerAccountResult, len(req.Items))
	secrets := make([]string, len(req.Items))
	bindings := make([]map[string]any, len(req.Items))
	fail := func(i int, err error) {
		var mixed *service.MixedChannelError
		if errors.As(err, &mixed) {
			err = infraerrors.Conflict("MIXED_CHANNEL", mixed.GroupName)
		}
		msg := infraerrors.Message(err)
		if secrets[i] != "" {
			msg = strings.ReplaceAll(msg, secrets[i], "[redacted]")
		}
		results[i] = providerAccountResult{Index: i, Status: "failed", Reason: infraerrors.Reason(err), Message: msg}
	}
	fromProvider := false
	for i := range req.Items {
		x := &req.Items[i]
		results[i].Index = i
		secrets[i] = strings.TrimSpace(x.APIKey)
		if err := x.prepare(req.Platform); err != nil {
			fail(i, err)
			continue
		}
		fromProvider = fromProvider || x.KeyID != ""
	}
	if fromProvider {
		// One login resolves every selected key.
		err = h.providerCatalog.withMatureProviderSession(ctx, id, 0, func(ctx context.Context, s *providerSession) error {
			keys, err := s.listKeys(ctx)
			if err != nil {
				return err
			}
			for i, x := range req.Items {
				if x.KeyID == "" || results[i].Status == "failed" {
					continue
				}
				key, err := s.resolveListedKey(ctx, x.KeyID, keys)
				if err != nil {
					fail(i, providerKeyError(err))
					continue
				}
				secrets[i], bindings[i] = key.secret, s.keyProvenance(id, key)
			}
			return nil
		})
		if err != nil {
			return nil, providerKeyError(err)
		}
	}
	for i, x := range req.Items {
		if results[i].Status == "failed" {
			continue
		}
		groupIDs := req.GroupIDs
		if x.GroupIDs != nil {
			groupIDs = *x.GroupIDs
		}
		var out providerAccountResult
		saveChoice := func(ctx context.Context, accountID int64) error {
			if x.RemoteGroup != "" || x.RemoteRate != nil {
				digest := service.ProviderObservationDigest(strings.TrimSpace(secrets[i]), base)
				return h.providerAccounts.SetProviderAccountChoice(ctx, accountID, x.RemoteGroup, x.RemoteRate, digest)
			}
			return nil
		}
		err := h.providerAccounts.ProviderAccountTransaction(ctx, id, base, func(ctx context.Context) error {
			current, err := catalog.GetMatureProvider(ctx, id)
			if err != nil {
				return err
			}
			if current.BaseURL != provider.BaseURL || current.AuthMode != provider.AuthMode {
				return service.ErrMatureProviderConflict
			}
			concurrency := x.Concurrency
			if concurrency == 0 {
				concurrency = req.Concurrency
			}
			if concurrency == 0 && current.MaxConcurrency != nil {
				concurrency = *current.MaxConcurrency
			}
			existing, err := h.providerAccounts.FindProviderKeyAccount(ctx, base, secrets[i], x.Platform)
			if err != nil {
				return err
			}
			if existing != nil {
				out = providerAccountResult{Index: i, Status: "member", AccountID: existing.AccountID}
				switch existing.ProviderID {
				case id:
					return nil
				case 0:
					out.Status = "linked"
					if err := h.providerAccounts.AttachProviderAccount(ctx, id, existing.AccountID); err != nil {
						return err
					}
					return saveChoice(ctx, existing.AccountID)
				default:
					return service.ErrProviderAccountElsewhere
				}
			}
			extra := map[string]any{}
			if bindings[i] != nil {
				extra[providerKeyBindingExtraKey] = bindings[i]
			}
			accountType, credentials, err := service.ProviderAccountCredentials(base, current.SiteType, x.Platform, secrets[i])
			if err != nil {
				return err
			}
			probe := false
			priority := 50
			if current.AuthMode == service.MatureProviderAuthModeKey {
				priority = 1
			}
			account, err := h.adminService.CreateAccount(ctx, &service.CreateAccountInput{
				Name: x.Name, Platform: x.Platform, Type: accountType, Credentials: credentials, Extra: extra,
				GroupIDs: groupIDs, Priority: priority, Concurrency: concurrency, ProbeEnabled: &probe,
				SkipDefaultGroupBind:  current.AuthMode != service.MatureProviderAuthModeKey,
				SkipMixedChannelCheck: x.ConfirmMixedChannelRisk,
			})
			if err != nil {
				return err
			}
			out = providerAccountResult{Index: i, Status: "created", AccountID: account.ID}
			if err := h.providerAccounts.AttachProviderAccount(ctx, id, account.ID); err != nil {
				return err
			}
			return saveChoice(ctx, account.ID)
		})
		if err != nil {
			slog.Warn("provider_account_add_failed", "provider_id", id, "index", i, "reason", infraerrors.Reason(err))
			fail(i, err)
			if out.Status == "member" {
				results[i].AccountID = out.AccountID // the account that already has the key
			}
			continue
		}
		results[i] = out
	}
	return results, nil
}

// RemoveProviderAccount ends the shared limit for one account. The account and
// its key stay as they are.
func (h *AccountHandler) RemoveProviderAccount(c *gin.Context) {
	if !h.providerAccountsReady(c) {
		return
	}
	id, e1 := strconv.ParseInt(c.Param("id"), 10, 64)
	accountID, e2 := strconv.ParseInt(c.Param("account_id"), 10, 64)
	if e1 != nil || e2 != nil || id < 1 || accountID < 1 {
		response.ErrorFrom(c, service.ErrMatureProviderValidation)
		return
	}
	middleware.SetAuditAction(c, "admin.provider.remove_account")
	middleware.SetAuditExtra(c, map[string]any{"provider_id": id, "account_id": accountID})
	ctx := c.Request.Context()
	if err := h.providerAccounts.DetachProviderAccount(ctx, id, accountID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	h.concurrencyService.ReloadProviderLimits(ctx)
	response.Success(c, gin.H{"removed": accountID})
}
