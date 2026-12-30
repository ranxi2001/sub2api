package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
)

// Keep presence and policy flags when an approved snapshot crosses a restart or gateway.
type catalogCard struct {
	Profile *CatalogProfile `json:"profile,omitempty"`
	Tariff  *CatalogTariff  `json:"tariff,omitempty"`
	LiteLLMModelPricing
	Source         string `json:"source"`
	Currency       string `json:"currency,omitempty"`
	ImageOnly      bool   `json:"image_only,omitempty"`
	ExplicitWrite  bool   `json:"explicit_write,omitempty"`
	Domestic       string `json:"domestic,omitempty"`
	OverrideInput  bool   `json:"override_input,omitempty"`
	OverrideOutput bool   `json:"override_output,omitempty"`
	OverrideRead   bool   `json:"override_read,omitempty"`
	Managed        bool   `json:"managed,omitempty"`
	ExactModel     bool   `json:"exact_model,omitempty"`
}

func snapshotCard(p *LiteLLMModelPricing) catalogCard {
	source := p.catalogSource
	if source == "" {
		source = "builtin"
	}
	c := catalogCard{LiteLLMModelPricing: *p, Source: source, Currency: p.sourceCurrency, ImageOnly: p.TokenPricingAbsent, ExplicitWrite: p.CacheCreationInputTokenCostExplicit, Domestic: p.domesticLedgerModel, OverrideInput: p.priceOverrides.input, OverrideOutput: p.priceOverrides.output, OverrideRead: p.priceOverrides.cacheRead, Managed: p.managedTokenRates}
	// Only the exported representation participates in comparisons and persistence.
	c.Profile = p.operatorProfile
	if p.operatorRule != nil {
		c.Tariff = p.operatorRule.tariff
	}
	c.operatorRule, c.operatorProfile = nil, nil
	c.catalogSource = ""
	c.sourceCurrency = ""
	c.ExactModel, c.exactModelPrice = p.exactModelPrice, false
	c.managedTokenRates = false
	c.domesticLedgerModel = ""
	c.priceOverrides = tokenPriceOverrides{}
	c.TokenPricingAbsent = false
	c.CacheCreationInputTokenCostExplicit = false
	return c
}
func (c catalogCard) price() *LiteLLMModelPricing {
	p := c.LiteLLMModelPricing
	p.catalogSource = c.Source
	p.sourceCurrency = c.Currency
	p.exactModelPrice = c.ExactModel
	// A remote catalog can supply prices, never executable rules or presentation metadata.
	if c.Source == "manual" {
		p.operatorProfile = c.Profile
		if c.Tariff != nil {
			p.operatorRule = c.Tariff.compile()
		}
	}
	p.TokenPricingAbsent = c.ImageOnly
	p.CacheCreationInputTokenCostExplicit = c.ExplicitWrite
	p.domesticLedgerModel = c.Domestic
	p.managedTokenRates = c.Managed
	p.priceOverrides = tokenPriceOverrides{input: c.OverrideInput, output: c.OverrideOutput, cacheRead: c.OverrideRead}
	return &p
}

type catalogCards map[string]catalogCard
type catalogLayers struct {
	// Display-only edits must not promote a synced price to a manual override.
	Profiles map[string]*CatalogProfile `json:"profiles,omitempty"`
	Base     catalogCards               `json:"base"`
	Synced   catalogCards               `json:"synced"`
}
type priceCatalogRuntime struct {
	requestFields pricingRequestFields
	profiles      map[string]*CatalogProfile
	db            *sql.DB
	revision      int64
	managed       bool
}

func (s *PricingService) catalogManaged() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.catalog.managed
}
func (s *PricingService) installFilePricesLocked(data map[string]*LiteLLMModelPricing) {
	if !s.catalog.managed {
		s.pricingData = data
	}
}

type catalogState struct {
	References  []catalogReference `json:"-"`
	Revision    int64              `json:"revision"`
	URL         string             `json:"url"`
	Minutes     int                `json:"minutes"`
	Active      catalogLayers      `json:"-"`
	Manual      catalogCards       `json:"-"`
	Pending     catalogCards       `json:"-"`
	Hash        string             `json:"hash"`
	PendingHash string             `json:"pending_hash"`
	Checked     *time.Time         `json:"checked_at"`
	Applied     *time.Time         `json:"applied_at"`
	Result      string             `json:"result"`
}

func (s *PricingService) readPriceCatalog(ctx context.Context) (*catalogState, error) {
	var st catalogState
	var active, manual, pending, refs []byte
	err := s.catalog.db.QueryRowContext(ctx, `SELECT revision,source_url,check_minutes,active,manual,pending,active_hash,pending_hash,checked_at,applied_at,check_result,review_sources FROM global_price_catalog WHERE id=1`).Scan(&st.Revision, &st.URL, &st.Minutes, &active, &manual, &pending, &st.Hash, &st.PendingHash, &st.Checked, &st.Applied, &st.Result, &refs)
	if err != nil {
		return nil, err
	}
	for _, part := range []struct {
		body   []byte
		target any
	}{{active, &st.Active}, {manual, &st.Manual}, {pending, &st.Pending}, {refs, &st.References}} {
		if len(part.body) > 0 {
			if err = json.Unmarshal(part.body, part.target); err != nil {
				return nil, err
			}
		}
	}
	return &st, nil
}
func (s *PricingService) installPriceCatalog(st *catalogState) {
	if st.Active.Base == nil {
		return
	}
	prices := make(map[string]*LiteLLMModelPricing, len(st.Active.Base)+len(st.Active.Synced))
	for _, layer := range []catalogCards{st.Active.Base, st.Active.Synced, st.Manual} {
		for name, c := range layer {
			prices[name] = c.price()
		}
	}
	for name, profile := range st.Active.Profiles {
		if p := prices[name]; p != nil {
			p.operatorProfile = profile
		}
	}
	var fields pricingRequestFields
	for _, p := range prices {
		fields.add(p.operatorRule)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.Revision <= s.catalog.revision {
		return
	}
	s.pricingData = prices
	s.catalog.requestFields = fields
	s.catalog.profiles = st.Active.Profiles
	s.catalog.managed = true
	s.catalog.revision = st.Revision
}
func (s *PricingService) refreshPriceCatalog(ctx context.Context) error {
	s.mu.RLock()
	rev := s.catalog.revision
	s.mu.RUnlock()
	var latest int64
	if err := s.catalog.db.QueryRowContext(ctx, "SELECT revision FROM global_price_catalog WHERE id=1").Scan(&latest); err != nil {
		return err
	}
	if latest <= rev {
		return nil
	}
	st, err := s.readPriceCatalog(ctx)
	if err == nil {
		s.installPriceCatalog(st)
	}
	return err
}
func (s *PricingService) startPriceCatalogWorker() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		var nextCheck time.Time
		for {
			select {
			case <-s.stopCh:
				return
			case now := <-tick.C:
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				err := s.refreshPriceCatalog(ctx)
				if err == nil && s.cfg.RunsBackgroundJobs() && !now.Before(nextCheck) {
					nextCheck = now.Add(time.Minute)
					err = s.checkCatalogIfDue(ctx)
				}
				s.tickBenchmarks(ctx, now)
				cancel()
				if err != nil {
					logger.LegacyPrintf("service.pricing", "[Pricing] Catalog refresh: %v", err)
				}
			}
		}
	}()
}
func (s *PricingService) checkCatalogIfDue(ctx context.Context) error {
	var rev int64
	err := s.catalog.db.QueryRowContext(ctx, `SELECT revision FROM global_price_catalog WHERE id=1 AND check_minutes>0 AND source_url<>'' AND (checked_at IS NULL OR checked_at + check_minutes * interval '1 minute' <= now())`).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.CheckPriceCatalog(ctx, rev, 0)
}
func invalidCatalog(message string) error {
	return infraerrors.BadRequest("INVALID_PRICE_CATALOG", message)
}
func staleCatalog() error {
	return infraerrors.Conflict("PRICE_CATALOG_CHANGED", "The price catalog changed. Refresh and review the latest revision.")
}
func (s *PricingService) editableCatalog(ctx context.Context, rev int64) (*catalogState, error) {
	st, err := s.readPriceCatalog(ctx)
	if err != nil {
		return nil, err
	}
	if rev != st.Revision {
		return nil, staleCatalog()
	}
	if st.Active.Base == nil {
		s.mu.RLock()
		st.Active.Base = make(catalogCards, len(s.pricingData))
		for n, p := range s.pricingData {
			st.Active.Base[n] = snapshotCard(p)
		}
		st.Hash = s.localHash
		s.mu.RUnlock()
		if u, err := s.catalogURL(s.cfg.Pricing.RemoteURL); err == nil {
			st.URL = u
		}
	}
	return st, nil
}
func (s *PricingService) savePriceCatalog(ctx context.Context, st *catalogState, actor int64, action string, changes any) error {
	active, err := json.Marshal(st.Active)
	if err != nil {
		return err
	}
	manual, err := json.Marshal(st.Manual)
	if err != nil {
		return err
	}
	pending, err := json.Marshal(st.Pending)
	if err != nil {
		return err
	}
	refs, err := json.Marshal(st.References)
	if err != nil {
		return err
	}
	audit, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	tx, err := s.catalog.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var newRev int64
	err = tx.QueryRowContext(ctx, `UPDATE global_price_catalog SET revision=revision+1,source_url=$2,check_minutes=$3,active=$4,manual=$5,pending=$6,active_hash=$7,pending_hash=$8,checked_at=$9,applied_at=$10,check_result=$11,review_sources=$12 WHERE id=1 AND revision=$1 RETURNING revision`, st.Revision, st.URL, st.Minutes, string(active), string(manual), string(pending), st.Hash, st.PendingHash, st.Checked, st.Applied, st.Result, string(refs)).Scan(&newRev)
	if errors.Is(err, sql.ErrNoRows) {
		return staleCatalog()
	}
	if err != nil {
		return err
	}
	if action != "check" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO global_price_catalog_audit (revision,actor_id,action,changes) VALUES ($1,$2,$3,$4)`, newRev, actor, action, string(audit)); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	st.Revision = newRev
	s.installPriceCatalog(st)
	return nil
}

const modelsDevURL = "https://models.dev/api.json"
const baseLLMURL = "https://basellm.github.io/llm-metadata/api/newapi/ratio_config-v1-base.json"

func (s *PricingService) catalogURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(raw) > 2048 {
		return "", invalidCatalog("Use a public HTTPS price file without credentials or query parameters.")
	}
	hosts := slices.Clone(s.cfg.Security.URLAllowlist.PricingHosts)
	if raw == modelsDevURL || raw == baseLLMURL || raw == openRouterCatalogURL {
		hosts = append(hosts, u.Hostname())
	}
	if configured, err := url.Parse(s.cfg.Pricing.RemoteURL); err == nil && raw == s.cfg.Pricing.RemoteURL {
		hosts = append(hosts, configured.Hostname())
	}
	validated, err := urlvalidator.ValidateHTTPSURL(raw, urlvalidator.ValidationOptions{AllowedHosts: hosts, RequireAllowlist: true})
	if err != nil {
		return "", invalidCatalog("Price source must use HTTPS and an allowed pricing host.")
	}
	return validated, nil
}
func (s *PricingService) ConfigurePriceCatalog(ctx context.Context, revision, actor int64, raw string, minutes int) error {
	u, err := s.catalogURL(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	if minutes < 0 || minutes > 10080 || (minutes > 0 && (minutes < 5 || u == "")) {
		return invalidCatalog("Choose manual checks or an interval between 5 and 10080 minutes.")
	}
	st, err := s.editableCatalog(ctx, revision)
	if err != nil {
		return err
	}
	before := map[string]any{"url": st.URL, "minutes": st.Minutes}
	if st.URL != u {
		st.Pending = nil
		st.References = nil
		st.PendingHash = ""
		st.Checked = nil
		st.Result = ""
	}
	st.URL = u
	st.Minutes = minutes
	return s.savePriceCatalog(ctx, st, actor, "configure", map[string]any{"before": before, "after": map[string]any{"url": u, "minutes": minutes}})
}
func (s *PricingService) CheckPriceCatalog(ctx context.Context, revision, actor int64) error {
	st, err := s.editableCatalog(ctx, revision)
	if err != nil {
		return err
	}
	raw := st.URL
	if raw == "" && st.Revision == 0 {
		raw = s.cfg.Pricing.RemoteURL
	}
	u, err := s.catalogURL(raw)
	if err != nil {
		return err
	}
	if u == "" {
		return invalidCatalog("Choose a price source first.")
	}
	st.URL = u
	client, ok := s.remoteClient.(catalogReader)
	if !ok {
		return invalidCatalog("Price source client unavailable.")
	}
	body, err := client.FetchCatalogJSON(ctx, u)
	var cards catalogCards
	var ignored map[string]bool
	if err == nil {
		cards, ignored, err = parseCatalogSource(u, body)
		if err == nil {
			for name, c := range cards {
				if base, ok := st.Active.Base[name]; ok && c.LiteLLMProvider == "" {
					c.LiteLLMProvider = base.LiteLLMProvider
					cards[name] = c
				}
			}
			for name := range ignored {
				if old, ok := st.Active.Synced[name]; ok && u != openRouterCatalogURL {
					cards[name] = old
				}
			}
		}
	} else {
		err = fmt.Errorf("price source request failed: %s", catalogFetchReason(err))
	}
	now := time.Now().UTC()
	st.Checked = &now
	st.Pending = nil
	st.References = nil
	st.PendingHash = ""
	if err != nil {
		st.Result = err.Error()
	} else {
		st.Pending = cards
		st.References = fetchCatalogReferences(ctx, client, u, st.changes())
		st.PendingHash = fmt.Sprintf("%x", sha256.Sum256(body))
		st.Result = fmt.Sprintf("OK · %d models · %d unsupported", len(cards), len(ignored))
	}
	if saveErr := s.savePriceCatalog(ctx, st, actor, "check", nil); saveErr != nil {
		return saveErr
	}
	if err != nil {
		return invalidCatalog(st.Result)
	}
	return nil
}
func catalogFetchReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if strings.HasPrefix(err.Error(), "HTTP ") {
		return err.Error()
	}
	return "connection or download error"
}

type CatalogEdit struct {
	ProfileOnly  bool            `json:"profile_only"`
	Profile      *CatalogProfile `json:"profile"`
	Tariff       *CatalogTariff  `json:"tariff"`
	ClearProfile bool            `json:"clear_profile"`
	ClearTariff  bool            `json:"clear_tariff"`
	Revision     int64           `json:"revision"`
	Model        string          `json:"model"`
	Provider     string          `json:"provider"`
	Currency     string          `json:"currency"`
	Input        *float64        `json:"input"`
	Output       *float64        `json:"output"`
	Read         *float64        `json:"read"`
	Write        *float64        `json:"write"`
	Reset        bool            `json:"reset"`
}

func (s *PricingService) EditPriceCatalog(ctx context.Context, actor int64, edit CatalogEdit, billing *BillingService) error {
	name := strings.ToLower(strings.TrimSpace(edit.Model))
	if !validCatalogName(name) || len(edit.Provider) > 128 {
		return invalidCatalog("Invalid model ID or provider.")
	}
	st, err := s.editableCatalog(ctx, edit.Revision)
	if err != nil {
		return err
	}
	current := st.effectiveCards()
	before, found := current[name]
	if !found {
		before, found = billing.catalogFallback(name)
	}
	if profile, ok := st.Active.Profiles[name]; ok {
		before.Profile = profile
	}
	if edit.ProfileOnly {
		if !found || edit.Reset || edit.Tariff != nil || edit.ClearTariff || edit.Input != nil || edit.Output != nil || edit.Read != nil || edit.Write != nil || edit.Provider != "" || edit.Currency != "" || (edit.Profile != nil) == edit.ClearProfile {
			return invalidCatalog("A display-only edit needs an existing model and either profile or clear_profile, without pricing fields.")
		}
		if edit.Profile != nil {
			if err := normalizeCatalogProfile(edit.Profile); err != nil {
				return err
			}
		}
		st.setCatalogProfile(name, edit.Profile)
		return s.savePriceCatalog(ctx, st, actor, "edit", map[string]any{
			"model": name, "profile_only": true, "before": before.Profile, "after": edit.Profile,
		})
	}
	if edit.Reset {
		if _, ok := st.Manual[name]; !ok {
			return invalidCatalog("No manual price exists for this model.")
		}
		delete(st.Manual, name)
	} else {
		c, err := manualCatalogCard(before, edit)
		if err != nil {
			return err
		}
		if st.Manual == nil {
			st.Manual = make(catalogCards)
		}
		st.setCatalogProfile(name, c.Profile)
		c.Profile = nil
		st.Manual[name] = c
	}
	after := cardAt(st.effectiveCards(), name)
	if after != nil {
		after.Profile = st.Active.Profiles[name]
	} else if edit.Reset {
		if _, exists := billing.catalogFallback(name); !exists {
			delete(st.Active.Profiles, name)
		}
	}
	return s.savePriceCatalog(ctx, st, actor, "edit", map[string]any{"model": name, "before": optionalCard(before, found), "after": after})
}

func (st *catalogState) setCatalogProfile(name string, profile *CatalogProfile) {
	if card, ok := st.Manual[name]; ok && card.Profile != nil {
		card.Profile = nil
		st.Manual[name] = card
	}
	if profile == nil {
		delete(st.Active.Profiles, name)
		return
	}
	if st.Active.Profiles == nil {
		st.Active.Profiles = make(map[string]*CatalogProfile)
	}
	st.Active.Profiles[name] = profile
}

// Look up the public ID exactly. Price aliases and upstream mappings must not
// leak another model's operator-supplied description or provider.
func (s *PricingService) catalogProfile(name string) (*CatalogProfile, string) {
	if s == nil {
		return nil, ""
	}
	name = strings.ToLower(strings.TrimSpace(name))
	s.mu.RLock()
	defer s.mu.RUnlock()
	profile := s.catalog.profiles[name]
	entry := s.pricingData[name]
	if profile == nil && entry != nil {
		profile = entry.operatorProfile
	}
	if profile == nil {
		return nil, ""
	}
	provider := profile.Provider
	if provider == "" && entry != nil {
		provider = entry.LiteLLMProvider
	}
	return profile, provider
}
func validCatalogName(n string) bool {
	return n != "" && len(n) <= 512 && strings.IndexFunc(n, func(r rune) bool { return r <= 32 || r == 127 }) < 0
}
func optionalCard(c catalogCard, ok bool) *catalogCard {
	if !ok {
		return nil
	}
	return &c
}
func cardAt(cards catalogCards, n string) *catalogCard { c, ok := cards[n]; return optionalCard(c, ok) }
func (st *catalogState) effectiveCards() catalogCards {
	c := maps.Clone(st.Active.Base)
	if c == nil {
		c = catalogCards{}
	}
	maps.Copy(c, st.Active.Synced)
	maps.Copy(c, st.Manual)
	return c
}
func (b *BillingService) catalogFallback(name string) (catalogCard, bool) {
	if p := domesticDefaultPricing(name); p != nil {
		return snapshotCard(p), true
	}
	p := b.fallbackPrices[name]
	if p == nil {
		return catalogCard{}, false
	}
	return snapshotCard(&LiteLLMModelPricing{InputCostPerToken: p.InputPricePerToken, OutputCostPerToken: p.OutputPricePerToken, CacheReadInputTokenCost: p.CacheReadPricePerToken, CacheCreationInputTokenCost: p.CacheCreationPricePerToken, CacheCreationInputTokenCostAbove1hr: p.CacheCreation1hPrice, CacheCreationInputTokenCost12h: p.CacheCreation12hPricePerToken, InputCostPerTokenPriority: p.InputPricePerTokenPriority, OutputCostPerTokenPriority: p.OutputPricePerTokenPriority, CacheReadInputTokenCostPriority: p.CacheReadPricePerTokenPriority, CacheCreationInputTokenCostPriority: p.CacheCreationPricePerTokenPriority, LongContextInputTokenThreshold: p.LongContextInputThreshold, LongContextInputCostMultiplier: p.LongContextInputMultiplier, LongContextOutputCostMultiplier: p.LongContextOutputMultiplier, InputCostPerImageToken: p.ImageInputPricePerToken, OutputCostPerImageToken: p.ImageOutputPricePerToken, CacheReadInputImageTokenCost: p.ImageCacheReadPricePerToken}), true
}

type catalogChange struct {
	Verification string            `json:"verification"`
	Evidence     []catalogEvidence `json:"evidence"`
	Model        string            `json:"model"`
	Kind         string            `json:"kind"`
	Conflict     bool              `json:"conflict"`
	Before       *catalogCard      `json:"before"`
	After        *catalogCard      `json:"after"`
}

func (st *catalogState) changes() []catalogChange {
	out := []catalogChange{}
	if st.Pending == nil {
		return out
	}
	current := st.effectiveCards()
	for n, next := range st.Pending {
		before, ok := current[n]
		_, manual := st.Manual[n]
		if st.URL == openRouterCatalogURL && manual {
			continue
		}
		kind := "changed"
		if !ok {
			kind = "added"
		}
		if ok && samePrice(before, next) && (!manual || samePrice(st.Active.Synced[n], next)) {
			continue
		}
		out = append(out, catalogChange{Model: n, Kind: kind, Conflict: manual, Before: optionalCard(before, ok), After: &next})
	}
	for n := range st.Active.Synced {
		// OpenRouter is a supplemental feed and has no authority to withdraw prices.
		if _, ok := st.Pending[n]; ok || st.URL == openRouterCatalogURL {
			continue
		}
		_, manual := st.Manual[n]
		out = append(out, catalogChange{Model: n, Kind: "removed", Conflict: manual, Before: cardAt(current, n), After: cardAt(st.Active.Base, n)})
	}
	for i := range out {
		st.checkChange(&out[i])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out
}
func samePrice(a, b catalogCard) bool { a.Source = b.Source; return reflect.DeepEqual(a, b) }
func (s *PricingService) ApplyPriceCatalog(ctx context.Context, revision, actor int64, hash string, selections map[string]string) error {
	st, err := s.editableCatalog(ctx, revision)
	if err != nil {
		return err
	}
	if hash == "" || hash != st.PendingHash || st.Pending == nil {
		return staleCatalog()
	}
	changes := st.changes()
	next, err := st.selectedPrices(changes, selections)
	if err != nil {
		return err
	}
	releasedManual := []string{}
	applied := []catalogChange{}
	for _, d := range changes {
		if _, selected := selections[d.Model]; selected {
			applied = append(applied, d)
			if d.Conflict {
				releasedManual = append(releasedManual, d.Model)
				delete(st.Manual, d.Model)
			}
		}
	}
	st.Active.Synced = next
	st.Hash, err = catalogDigest(next)
	if err != nil {
		return err
	}
	refs := st.referenceStatus()
	// Keep the remaining rows available when the admin approves a subset. A
	// full apply consumes the preview even if a reference differs from primary.
	if len(selections) == len(changes) {
		st.Pending = nil
		st.References = nil
		st.PendingHash = ""
	} else {
		for n := range selections {
			if c, ok := next[n]; ok {
				st.Pending[n] = c
			} else {
				delete(st.Pending, n)
			}
		}
	}
	now := time.Now().UTC()
	st.Applied = &now
	return s.savePriceCatalog(ctx, st, actor, "apply", map[string]any{"hash": hash, "source_changes": applied, "released_manual": releasedManual, "selected_sources": selections, "reference_sources": refs, "active_hash": st.Hash})
}

func (st *catalogState) referenceStatus() []catalogReference {
	refs := slices.Clone(st.References)
	for i := range refs {
		refs[i].Prices = nil
	}
	return refs
}

type catalogRow struct {
	Model string `json:"model"`
	// Facts are the automatic specifications, before the profile's own values.
	Facts ModelFacts `json:"facts"`
	catalogCard
}

func (s *PricingService) PriceCatalog(ctx context.Context, billing *BillingService) (any, error) {
	st, err := s.readPriceCatalog(ctx)
	if err != nil {
		return nil, err
	}
	cards := st.effectiveCards()
	managed := st.Active.Base != nil
	if !managed {
		s.mu.RLock()
		for n, p := range s.pricingData {
			cards[n] = snapshotCard(p)
		}
		st.Hash = s.localHash
		s.mu.RUnlock()
		if u, err := s.catalogURL(s.cfg.Pricing.RemoteURL); err == nil {
			st.URL = u
		}
	}
	for n := range billing.fallbackPrices {
		if _, ok := cards[n]; !ok {
			cards[n], _ = billing.catalogFallback(n)
		}
	}
	for n := range billing.domesticFallbackPrices {
		if _, ok := cards[n]; !ok {
			cards[n], _ = billing.catalogFallback(n)
		}
	}
	rows := make([]catalogRow, 0, len(cards))
	for n, c := range cards {
		c.Currency = catalogOriginalCurrency(c.Currency, c.Domestic)
		if profile := st.Active.Profiles[n]; profile != nil {
			c.Profile = profile
		}
		facts := s.automaticModelFacts(n)
		facts.Scores = nil
		rows = append(rows, catalogRow{Model: n, Facts: facts, catalogCard: c})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Model < rows[j].Model })
	return map[string]any{"status": st, "reference_sources": st.referenceStatus(), "reference_urls": defaultCatalogReferences(st.URL), "managed": managed, "rows": rows, "changes": st.changes()}, nil
}
