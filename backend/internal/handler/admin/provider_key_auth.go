package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
)

const providerProbeWorkers = 6

type providerKeyDependencies struct {
	probe    *service.UpstreamBillingProbeService
	members  service.ProviderAccountRepository
	accounts service.AdminService
}

type providerInspectRow struct {
	Ref         string   `json:"ref"`
	APIKey      string   `json:"api_key"`
	AccountID   int64    `json:"account_id"`
	RemoteGroup string   `json:"remote_group"`
	RemoteRate  *float64 `json:"remote_rate"`
}

type providerInspectResult struct {
	service.ProviderKeyObservation
	Ref               string   `json:"ref"`
	ExistingPlatforms []string `json:"existing_platforms,omitempty"`
}

func (h *AccountHandler) InspectProvider(c *gin.Context) {
	if !h.providerAccountsReady(c) {
		return
	}
	probe := h.upstreamBillingProbe
	if probe == nil {
		response.Error(c, http.StatusServiceUnavailable, "Upstream queries are unavailable")
		return
	}
	var in struct {
		ProviderID int64                `json:"provider_id"`
		BaseURL    string               `json:"base_url"`
		Rows       []providerInspectRow `json:"rows"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	if c.ShouldBindJSON(&in) != nil || in.ProviderID < 0 || len(in.Rows) > 20 {
		response.ErrorFrom(c, service.ErrMatureProviderValidation)
		return
	}
	ctx := c.Request.Context()
	if in.ProviderID != 0 {
		provider, err := h.getProvider(ctx, in.ProviderID)
		if err != nil {
			matureProviderError(c, err)
			return
		}
		in.BaseURL = provider.BaseURL
	}
	root, err := service.ProviderSiteRoot(in.BaseURL)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	accountIDs := make([]int64, 0, len(in.Rows))
	for i := range in.Rows {
		row := &in.Rows[i]
		row.APIKey = strings.TrimSpace(row.APIKey)
		if len(row.Ref) > 120 || len(row.APIKey) > 4096 || strings.ContainsAny(row.APIKey, "\r\n\x00") ||
			(row.AccountID > 0) == (row.APIKey != "") || row.AccountID < 0 || len(row.RemoteGroup) > 512 ||
			row.RemoteRate != nil && (*row.RemoteRate < 0 || *row.RemoteRate > 1e9) {
			response.ErrorFrom(c, service.ErrMatureProviderValidation)
			return
		}
		if row.AccountID > 0 {
			accountIDs = append(accountIDs, row.AccountID)
		}
	}
	accounts, err := getProviderAccounts(ctx, h.adminService, accountIDs)
	if err != nil {
		response.InternalError(c, "Account lookup failed")
		return
	}
	keys := make([]string, 0, len(in.Rows))
	for _, row := range in.Rows {
		if row.APIKey != "" {
			keys = append(keys, row.APIKey)
		} else if account := accounts[row.AccountID]; account != nil {
			if key := account.GetCredential("api_key"); key != "" {
				keys = append(keys, key)
			}
		}
	}
	for _, row := range in.Rows {
		for _, key := range keys {
			if strings.Contains(row.Ref, key) {
				response.ErrorFrom(c, service.ErrMatureProviderValidation)
				return
			}
		}
	}
	site := probe.InspectProviderSite(ctx, root)
	if site.FailureReason == service.ProviderProbeUnreachable {
		for _, row := range in.Rows {
			account := accounts[row.AccountID]
			if account != nil && account.Proxy != nil {
				fallback := probe.InspectProviderSiteForAccount(ctx, root, account)
				if fallback.FailureReason == "" {
					site = fallback
				}
				break
			}
		}
	}
	site.Groups = filterPrivateProviderGroups(site.Groups, keys)
	rows := make([]providerInspectResult, len(in.Rows))
	var work errgroup.Group
	work.SetLimit(providerProbeWorkers)
	for i, row := range in.Rows {
		work.Go(func() error {
			out := providerInspectResult{Ref: row.Ref}
			account := accounts[row.AccountID]
			if row.AccountID > 0 && account == nil {
				out.FailureReason = service.ProviderProbeUnsupported
			} else {
				out.ProviderKeyObservation = probe.InspectProviderKey(ctx, site, account, service.ProviderKeyProbeInput{
					APIKey: row.APIKey, ChosenGroup: row.RemoteGroup, ChosenRate: row.RemoteRate, IncludeModels: true,
				})
			}
			if row.APIKey != "" {
				platforms, err := h.providerAccounts.FindProviderKeyPlatforms(ctx, root, row.APIKey)
				if err != nil {
					return err
				}
				out.ExistingPlatforms = platforms
			}
			out.Groups = filterPrivateProviderGroups(out.Groups, keys)
			for _, key := range keys {
				if strings.Contains(out.Group, key) {
					out.Group = ""
				}
			}
			rows[i] = out
			return nil
		})
	}
	if err := work.Wait(); err != nil {
		response.InternalError(c, "Account lookup failed")
		return
	}
	response.Success(c, struct {
		service.ProviderSiteInspection
		Rows []providerInspectResult `json:"rows"`
	}{site, rows})
}

func filterPrivateProviderGroups(groups []service.ProviderKeyGroup, keys []string) []service.ProviderKeyGroup {
	result := make([]service.ProviderKeyGroup, 0, len(groups))
	for _, group := range groups {
		omit := false
		for _, key := range keys {
			omit = omit || strings.Contains(group.Name, key) || strings.Contains(group.Description, key)
		}
		if !omit {
			result = append(result, group)
		}
	}
	return result
}

func (h *AccountHandler) getProvider(ctx context.Context, id int64) (*service.MatureProvider, error) {
	repository, err := h.providerCatalog.channelService.MatureProviderRepository()
	if err != nil {
		return nil, err
	}
	return repository.GetMatureProvider(ctx, id)
}

type providerDiscoveredAccount struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

type providerDiscovery struct {
	BaseURL    string                      `json:"base_url"`
	ProviderID int64                       `json:"provider_id,omitempty"`
	Count      int                         `json:"count"`
	Accounts   []providerDiscoveredAccount `json:"accounts"`
}

func (h *AccountHandler) DiscoverProviderAccounts(c *gin.Context) {
	if !h.providerAccountsReady(c) {
		return
	}
	ctx := c.Request.Context()
	candidates, err := h.providerAccounts.ListProviderAccountCandidates(ctx)
	if err != nil {
		response.InternalError(c, "Account discovery failed")
		return
	}
	catalog, err := h.providerCatalog.channelService.MatureProviderRepository()
	if err != nil {
		matureProviderError(c, err)
		return
	}
	ids := make(map[string]int64)
	for page := 1; ; page++ {
		providers, err := catalog.ListMatureProviders(ctx, "", "", page, 100)
		if err != nil {
			matureProviderError(c, err)
			return
		}
		for _, provider := range providers.Items {
			root, err := service.ProviderSiteRoot(provider.BaseURL)
			if err == nil && (ids[root] == 0 || provider.ID < ids[root]) {
				ids[root] = provider.ID
			}
		}
		if int64(page*100) >= providers.Total || len(providers.Items) == 0 {
			break
		}
	}
	found := make(map[string][]providerDiscoveredAccount)
	for _, candidate := range candidates {
		account := &service.Account{Platform: candidate.Platform, Type: candidate.Type, Credentials: map[string]any{
			"base_url": candidate.BaseURL,
		}}
		if candidate.ChatURL != "" {
			account.Credentials["api_protocol"] = candidate.Protocol
			account.Credentials["api_base_urls"] = map[string]any{service.APIProtocolChatCompletions: candidate.ChatURL}
		}
		root, err := service.ProviderAccountSiteRoot(account)
		if err != nil || service.ProviderAccountUsesOfficialSite(account) {
			continue
		}
		found[root] = append(found[root], providerDiscoveredAccount{candidate.AccountID, candidate.Name, candidate.Platform})
	}
	items := make([]providerDiscovery, 0, len(found))
	for root, accounts := range found {
		items = append(items, providerDiscovery{root, ids[root], len(accounts), accounts})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].BaseURL < items[j].BaseURL })
	response.Success(c, gin.H{"items": items})
}

func (h *AccountHandler) ImportProviderAccounts(c *gin.Context) {
	if !h.providerAccountsReady(c) {
		return
	}
	var in struct {
		AccountIDs  []int64 `json:"account_ids"`
		FollowLimit bool    `json:"follow_limit"`
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if err != nil || id <= 0 || c.ShouldBindJSON(&in) != nil || len(in.AccountIDs) == 0 || len(in.AccountIDs) > maxProviderAccountsPerRequest {
		response.ErrorFrom(c, service.ErrMatureProviderValidation)
		return
	}
	ctx := c.Request.Context()
	provider, err := h.getProvider(ctx, id)
	if err != nil {
		matureProviderError(c, err)
		return
	}
	root, err := service.ProviderSiteRoot(provider.BaseURL)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	middleware.SetAuditAction(c, "admin.provider.import_accounts")
	middleware.SetAuditExtra(c, map[string]any{"provider_id": id, "count": len(in.AccountIDs)})
	items := make([]providerAccountResult, len(in.AccountIDs))
	for i, accountID := range in.AccountIDs {
		item := providerAccountResult{Index: i, AccountID: accountID, Status: "linked"}
		err := h.providerAccounts.ProviderAccountTransaction(ctx, id, root, func(tx context.Context) error {
			current, err := h.getProvider(tx, id)
			if err != nil {
				return err
			}
			if current.BaseURL != provider.BaseURL {
				return service.ErrMatureProviderConflict
			}
			// Attach holds the account row lock for the credential check. The
			// membership and any hold marker roll back on an address mismatch.
			if err := h.providerAccounts.AttachProviderAccount(tx, id, accountID); err != nil {
				return err
			}
			account, err := h.adminService.GetAccount(tx, accountID)
			if err != nil {
				return err
			}
			address, err := service.ProviderAccountSiteRoot(account)
			if err != nil || address != root {
				return service.ErrMatureProviderValidation
			}
			if !in.FollowLimit {
				return nil
			}
			limit := providerConcurrency(current.MaxConcurrency)
			result, err := h.adminService.BulkUpdateAccounts(tx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{accountID}, Concurrency: &limit})
			if err != nil || result == nil || result.Failed != 0 {
				return infraerrors.Conflict("PROVIDER_ACCOUNT_LIMIT_UPDATE", "Could not update the account limit")
			}
			return nil
		})
		if err != nil {
			item.Status, item.Reason, item.Message = "failed", infraerrors.Reason(err), infraerrors.Message(err)
		}
		items[i] = item
	}
	h.concurrencyService.ReloadProviderLimits(ctx)
	response.Success(c, gin.H{"items": items})
}

func (h *AccountHandler) SetProviderHold(c *gin.Context) {
	if !h.providerAccountsReady(c) {
		return
	}
	var in struct {
		Held    *bool `json:"held"`
		Confirm bool  `json:"confirm"`
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if err != nil || id <= 0 || c.ShouldBindJSON(&in) != nil || in.Held == nil {
		response.ErrorFrom(c, service.ErrMatureProviderValidation)
		return
	}
	repository, ok := h.providerAccounts.(service.ProviderHoldRepository)
	if !ok {
		response.Error(c, http.StatusServiceUnavailable, "Upstream status is unavailable")
		return
	}
	middleware.SetAuditAction(c, "admin.provider.change_status")
	middleware.SetAuditExtra(c, map[string]any{"provider_id": id, "held": *in.Held})
	groups, err := repository.SetProviderHold(c.Request.Context(), id, *in.Held, in.Confirm)
	if errors.Is(err, service.ErrProviderHoldEmptiesGroups) {
		raw, _ := json.Marshal(groups)
		response.ErrorWithDetails(c, http.StatusConflict, "Some groups would have no available accounts", "PROVIDER_HOLD_EMPTIES_GROUPS", map[string]string{"groups": string(raw)})
		return
	}
	if err != nil {
		matureProviderError(c, err)
		return
	}
	response.Success(c, gin.H{"held": *in.Held})
}

func providerConcurrency(limit *int) int {
	if limit == nil {
		return 0
	}
	return *limit
}

func getProviderAccounts(ctx context.Context, accounts service.AdminService, ids []int64) (map[int64]*service.Account, error) {
	result := make(map[int64]*service.Account, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	items, err := accounts.GetAccountsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, account := range items {
		result[account.ID] = account
	}
	return result, nil
}

func (h *AccountHandler) updateProviderWithAccountLimits(ctx context.Context, catalog service.MatureProviderRepository, id int64, input service.MatureProviderInput) (*service.MatureProvider, error) {
	var updated *service.MatureProvider
	err := h.providerAccounts.ProviderAccountTransaction(ctx, id, "", func(tx context.Context) error {
		current, err := catalog.GetMatureProvider(tx, id)
		if err != nil {
			return err
		}
		updated, err = catalog.UpdateMatureProvider(tx, id, input)
		if err != nil {
			return err
		}
		oldLimit, newLimit := providerConcurrency(current.MaxConcurrency), providerConcurrency(updated.MaxConcurrency)
		if oldLimit == newLimit {
			return nil
		}
		ids, err := h.providerAccounts.LockProviderLimitFollowers(tx, id, oldLimit)
		if err != nil || len(ids) == 0 {
			return err
		}
		result, err := h.adminService.BulkUpdateAccounts(tx, &service.BulkUpdateAccountsInput{AccountIDs: ids, Concurrency: &newLimit})
		if err != nil {
			return err
		}
		if result == nil || result.Success != len(ids) {
			return infraerrors.Conflict("PROVIDER_ACCOUNT_LIMIT_UPDATE", "Could not update the account limits")
		}
		return nil
	})
	return updated, err
}
