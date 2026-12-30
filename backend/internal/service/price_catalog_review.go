package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"strings"
)

const liteLLMReferenceURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"

type catalogReader interface {
	FetchCatalogJSON(context.Context, string) ([]byte, error)
}
type catalogReference struct {
	URL    string       `json:"url"`
	Hash   string       `json:"hash,omitempty"`
	Error  string       `json:"error,omitempty"`
	Prices catalogCards `json:"prices,omitempty"`
}
type catalogEvidence struct {
	URL    string       `json:"url"`
	Price  *catalogCard `json:"price"`
	Status string       `json:"status"`
}

func defaultCatalogReferences(primary string) []string {
	parsed, err := url.Parse(primary)
	if err != nil {
		return nil
	}
	host := strings.ToLower(parsed.Hostname())
	path := strings.ToLower(parsed.Path)
	refs := []string{}
	if host != "models.dev" && !strings.HasPrefix(path, "/anomalyco/models.dev/") && !strings.HasPrefix(path, "/sst/models.dev/") {
		refs = append(refs, modelsDevURL)
	}
	isLiteLLMFeed := host == "raw.githubusercontent.com" && (strings.HasPrefix(path, "/berriai/litellm/") || strings.HasPrefix(path, "/wei-shaw/model-price-repo/"))
	if !isLiteLLMFeed {
		refs = append(refs, liteLLMReferenceURL)
	}
	return refs
}

// Store evidence only for candidate changes, from the same check the admin reviews.
func fetchCatalogReferences(ctx context.Context, client catalogReader, primary string, changes []catalogChange) []catalogReference {
	if len(changes) == 0 {
		return nil
	}
	urls := defaultCatalogReferences(primary)
	refs := make([]catalogReference, len(urls))
	results := make(chan struct {
		index int
		ref   catalogReference
	}, len(urls))
	for i, u := range urls {
		go func() {
			r := catalogReference{URL: u}
			data, err := client.FetchCatalogJSON(ctx, u)
			if err != nil {
				r.Error = catalogFetchReason(err)
			} else {
				r.Hash = fmt.Sprintf("%x", sha256.Sum256(data))
				var prices catalogCards
				prices, err = referencePrices(u, data, changes)
				if err != nil {
					r.Error = err.Error()
				} else {
					r.Prices = catalogCards{}
					for _, d := range changes {
						if c, ok := prices[d.Model]; ok {
							r.Prices[d.Model] = c
						}
					}
				}
			}
			results <- struct {
				index int
				ref   catalogReference
			}{i, r}
		}()
	}
	for range urls {
		result := <-results
		refs[result.index] = result.ref
	}
	return refs
}

func referencePrices(u string, body []byte, changes []catalogChange) (catalogCards, error) {
	if u == liteLLMReferenceURL {
		var raw map[string]json.RawMessage
		if json.Unmarshal(body, &raw) != nil || raw == nil {
			return nil, fmt.Errorf("invalid reference JSON")
		}
		wanted := map[string]bool{}
		for _, d := range changes {
			wanted[d.Model] = true
		}
		selected := map[string]json.RawMessage{}
		for n, value := range raw {
			key := strings.ToLower(n)
			if wanted[key] {
				if _, ok := selected[key]; ok {
					return nil, fmt.Errorf("ambiguous reference model %s", key)
				}
				selected[key] = value
			}
		}
		if len(selected) == 0 {
			return nil, nil
		}
		var err error
		body, err = json.Marshal(selected)
		if err != nil {
			return nil, err
		}
	}
	prices, _, err := parseCatalogSource(u, body)
	return prices, err
}
func equivalentCatalogRates(a, b catalogCard) bool {
	// Provider/mode labels and local provenance are not prices. Preserve all
	// monetary fields, tier thresholds and explicit write/absent semantics.
	left, right := a.LiteLLMModelPricing, b.LiteLLMModelPricing
	left.LiteLLMProvider = right.LiteLLMProvider
	left.Mode = right.Mode
	left.SupportsServiceTier = right.SupportsServiceTier
	left.SupportsPromptCaching = right.SupportsPromptCaching
	if a.ImageOnly != b.ImageOnly || a.ExplicitWrite != b.ExplicitWrite {
		return false
	}
	// Decimal USD/M converted to USD/token can differ by one floating-point ulp.
	lv, rv := reflect.ValueOf(&left).Elem(), reflect.ValueOf(right)
	for i := 0; i < lv.NumField(); i++ {
		l, r := lv.Field(i), rv.Field(i)
		if l.Kind() == reflect.Float64 && l.CanSet() && closeCatalogRate(l.Float(), r.Float()) {
			l.SetFloat(r.Float())
		}
	}
	if left.CacheCreationInputTokenCost12h != nil && right.CacheCreationInputTokenCost12h != nil && closeCatalogRate(*left.CacheCreationInputTokenCost12h, *right.CacheCreationInputTokenCost12h) {
		left.CacheCreationInputTokenCost12h = right.CacheCreationInputTokenCost12h
	}
	return reflect.DeepEqual(left, right)
}
func closeCatalogRate(a, b float64) bool {
	return a == b || math.Abs(a-b) <= 1e-12*math.Max(math.Abs(a), math.Abs(b))
}
func (st *catalogState) checkChange(d *catalogChange) {
	d.Verification = "unverified"
	matched := false
	different := false
	for _, r := range st.References {
		e := catalogEvidence{URL: r.URL, Price: cardAt(r.Prices, d.Model), Status: "missing"}
		switch {
		case r.Error != "":
			e.Status = "unavailable"
		case e.Price != nil && d.Kind != "removed" && d.After != nil && equivalentCatalogRates(*e.Price, *d.After):
			e.Status = "matched"
			matched = true
		case e.Price != nil:
			e.Status = "different"
			different = true
		}
		d.Evidence = append(d.Evidence, e)
	}
	if different {
		d.Verification = "different"
	} else if matched && d.Kind != "removed" {
		d.Verification = "matched"
	}
}

// Resolve model/source selections against the exact server-side preview. The
// reference verdict is advisory. Unselected models retain their active price.
func (st *catalogState) selectedPrices(changes []catalogChange, selections map[string]string) (catalogCards, error) {
	if len(selections) == 0 {
		return nil, invalidCatalog("Select at least one model price.")
	}
	rows := make(map[string]catalogChange, len(changes))
	for _, d := range changes {
		rows[d.Model] = d
	}
	next := make(catalogCards, len(st.Active.Synced)+len(selections))
	for n, c := range st.Active.Synced {
		next[n] = c
	}
	for name, source := range selections {
		d, ok := rows[name]
		if !ok {
			return nil, invalidCatalog("Selected model is not in the reviewed preview.")
		}
		if source == "primary" {
			if c, ok := st.Pending[name]; ok {
				next[name] = c
			} else {
				delete(next, name)
			}
			continue
		}
		var quote *catalogCard
		for _, e := range d.Evidence {
			if e.URL == source && e.Status != "unavailable" {
				quote = e.Price
				break
			}
		}
		if quote == nil {
			return nil, invalidCatalog("The selected source has no price for this model in the preview.")
		}
		c := *quote
		if st.URL == openRouterCatalogURL {
			c.ExactModel = true
		}
		if c.LiteLLMProvider == "" && d.After != nil {
			c.LiteLLMProvider = d.After.LiteLLMProvider
		}
		next[name] = c
	}
	return next, nil
}
func catalogDigest(cards catalogCards) (string, error) {
	data, err := json.Marshal(cards)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
