package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const maxProviderAccountsPerRequest = 100

var providerAccountPlatforms = []string{service.PlatformOpenAI, service.PlatformAnthropic, service.PlatformGemini, service.PlatformGrok}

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
	if accountErr == nil && providerErr == nil {
		for i := range items {
			sum := 0
			for _, m := range items[i].Accounts {
				sum += m.InUse
			}
			// Unlimited accounts hold only a provider slot; providers without a
			// limit hold only account slots. The larger count is the real one.
			used := max(sum, providerLoads[items[i].ProviderID])
			items[i].InUse = &used
		}
	}
	response.Success(c, gin.H{"items": items})
}

type addProviderAccountsRequest struct {
	Platform    string  `json:"platform"`
	GroupIDs    []int64 `json:"group_ids"`
	Concurrency int     `json:"concurrency"`
	Items       []struct {
		Name        string `json:"name"`
		KeyID       string `json:"key_id"`
		APIKey      string `json:"api_key"`
		Concurrency int    `json:"concurrency"`
	} `json:"items"`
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
	if !slices.Contains(providerAccountPlatforms, r.Platform) || len(r.Items) == 0 || len(r.Items) > maxProviderAccountsPerRequest || len(r.GroupIDs) > 200 || r.Concurrency < 0 || r.Concurrency > 1000000 {
		return service.ErrMatureProviderValidation
	}
	for i := range r.Items {
		x := &r.Items[i]
		x.Name, x.APIKey = strings.TrimSpace(x.Name), strings.TrimSpace(x.APIKey)
		if x.Name == "" || utf8.RuneCountInString(x.Name) > 100 || x.Concurrency < 0 || x.Concurrency > 1000000 || (x.KeyID == "") == (x.APIKey == "") ||
			x.KeyID != "" && !validProviderKeyID(x.KeyID) || len(x.APIKey) > 4096 || strings.ContainsAny(x.APIKey, "\r\n\x00") {
			return service.ErrMatureProviderValidation
		}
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
	base := strings.TrimRight(provider.BaseURL, "/")
	if req.Platform == service.PlatformGrok {
		base += "/v1"
	}
	results := make([]providerAccountResult, len(req.Items))
	secrets := make([]string, len(req.Items))
	bindings := make([]map[string]any, len(req.Items))
	fail := func(i int, err error) {
		var mixed *service.MixedChannelError
		if errors.As(err, &mixed) {
			err = infraerrors.Conflict("MIXED_CHANNEL", mixed.GroupName)
		}
		results[i] = providerAccountResult{Index: i, Status: "failed", Reason: infraerrors.Reason(err), Message: infraerrors.Message(err)}
	}
	fromProvider := false
	for i, x := range req.Items {
		results[i].Index = i
		secrets[i] = x.APIKey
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
				if x.KeyID == "" {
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
		concurrency := x.Concurrency
		if concurrency == 0 {
			concurrency = req.Concurrency
		}
		if concurrency == 0 && provider.MaxConcurrency != nil {
			concurrency = *provider.MaxConcurrency
		}
		var out providerAccountResult
		err := h.providerAccounts.ProviderAccountTransaction(ctx, id, provider.BaseURL, func(ctx context.Context) error {
			existing, err := h.providerAccounts.FindProviderKeyAccount(ctx, provider.BaseURL, secrets[i])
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
					return h.providerAccounts.AttachProviderAccount(ctx, id, existing.AccountID)
				default:
					return service.ErrProviderAccountElsewhere
				}
			}
			extra := map[string]any{}
			if bindings[i] != nil {
				extra[providerKeyBindingExtraKey] = bindings[i]
			}
			probe := false
			account, err := h.adminService.CreateAccount(ctx, &service.CreateAccountInput{
				Name: x.Name, Platform: req.Platform, Type: service.AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": secrets[i], "base_url": base}, Extra: extra,
				GroupIDs: req.GroupIDs, Priority: 50, Concurrency: concurrency, ProbeEnabled: &probe, SkipDefaultGroupBind: true,
			})
			if err != nil {
				return err
			}
			out = providerAccountResult{Index: i, Status: "created", AccountID: account.ID}
			return h.providerAccounts.AttachProviderAccount(ctx, id, account.ID)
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
