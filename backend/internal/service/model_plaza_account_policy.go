package service

import "strings"

type plazaModelKey struct {
	platform string
	name     string
}

type plazaAccountCatalog struct {
	names         map[string]map[string]bool
	wildcards     map[string][]Account
	upstream      map[plazaModelKey]string
	upstreamLimit *channelCache
}

// Enumerate each account separately: a mapped account must neither suppress
// another account's defaults nor borrow its group permissions.
func plazaAccountModels(group *Group, accounts []Account, upstreamLimit *channelCache) plazaAccountCatalog {
	catalog := plazaAccountCatalog{
		names:         make(map[string]map[string]bool),
		wildcards:     make(map[string][]Account),
		upstream:      make(map[plazaModelKey]string),
		upstreamLimit: upstreamLimit,
	}
	for _, account := range accounts {
		if !account.IsSchedulable() {
			continue
		}
		platform := group.Platform
		if platform == PlatformComposite {
			platform = account.Platform
		}
		if !isConcreteRequestPlatform(platform) || (account.Platform != platform && !mixedListingAccountAllowed(platform, &account)) {
			continue
		}
		// The batch snapshot is read-only during this request. Resolve its
		// mapping once rather than hashing all of its keys for every model.
		account.PrepareSharedSnapshot()
		ids := availableModelsFromAccounts([]Account{account}, &group.ID, platform)
		mapping := account.GetModelMapping()
		if account.IsOpenAIPassthroughEnabled() && !account.IsOpenAIPassthroughModelFilterEnabled() && !account.hasOAuthInitialModelSelection() {
			mapping = nil // old mappings are ignored by unfiltered passthrough
		}
		if ids == nil && len(mapping) == 0 {
			switch {
			case platform == PlatformDeepseek:
				ids = deepseekServableModels
			case !IsMultiProtocolAPIKeyProvider(platform):
				ids = DefaultModelIDsForPlatform(platform)
			}
		}
		// An exact group restriction can filter out the literal pattern before
		// listing. Match concrete candidates against the original account rule.
		for pattern := range mapping {
			if strings.HasSuffix(pattern, "*") {
				catalog.wildcards[platform] = append(catalog.wildcards[platform], account)
				ids = append(ids, groupAllowedConcreteModels(&account, &group.ID)...)
				break
			}
		}
		names := catalog.names[platform]
		if names == nil {
			names = make(map[string]bool)
			catalog.names[platform] = names
		}
		for _, id := range ids {
			if strings.Contains(id, "*") {
				continue
			}
			if account.Platform != platform && !mixedListingModelAllowed(platform, id) {
				continue
			}
			if account.IsModelSupportedInGroup(&group.ID, id) && catalog.recordBillingTarget(group.ID, &account, plazaModelKey{platform, id}) {
				names[id] = true
			}
		}
	}
	return catalog
}

// Track the actual billing model for each supported public ID. A group with
// multiple account targets cannot advertise one unambiguous upstream price.
func (catalog plazaAccountCatalog) recordBillingTarget(groupID int64, account *Account, key plazaModelKey) bool {
	// The gateway applies upstream restrictions per account. Eliminate blocked
	// routes before deciding whether the remaining accounts agree on a price.
	var mapped, upstream string
	if account.IsOpenAI() {
		mapped, upstream = resolveOpenAIForwardMappedModels(account, key.name, false)
	} else {
		mapped = account.GetMappedModel(key.name)
		upstream = mapped
		if catalog.upstreamLimit != nil && account.Platform == PlatformAntigravity {
			upstream = resolveAccountUpstreamModel(account, key.name)
		}
	}
	if catalog.upstreamLimit != nil && lookupChannelPriceRule(catalog.upstreamLimit, groupID, key.platform, upstream) == nil {
		return false
	}
	if prior, found := catalog.upstream[key]; found && prior != mapped {
		mapped = ""
	}
	catalog.upstream[key] = mapped
	return true
}

func (catalog plazaAccountCatalog) allows(group *Group, model plazaModelKey) bool {
	target := model.name
	allowed := catalog.names[model.platform][target]
	// An explicit account pattern can cover a concrete priced name. An empty
	// mapping is not a wildcard: it only contributes the gateway's catalog.
	for i := range catalog.wildcards[model.platform] {
		account := &catalog.wildcards[model.platform][i]
		if account.Platform != model.platform && !mixedListingModelAllowed(model.platform, target) {
			continue
		}
		if account.IsOpenAI() && isHiddenOpenAISubscriptionModel(account, resolveOpenAIAccountUpstreamModelForRequest(account, target, false)) {
			continue
		}
		if mappingSupportsRequestedModel(account.GetModelMapping(), target) && account.IsModelSupportedInGroup(&group.ID, target) &&
			catalog.recordBillingTarget(group.ID, account, model) {
			allowed = true
		}
	}
	return allowed
}

func channelMappedTargetForPlaza(ch *Channel, platform, modelName string) string {
	if ch == nil || len(ch.ModelMapping) == 0 {
		return ""
	}
	mapping := ch.ModelMapping[platform]
	if len(mapping) == 0 {
		return ""
	}
	if target := strings.TrimSpace(mapping[modelName]); target != "" {
		return target
	}
	for src, target := range mapping {
		if strings.EqualFold(strings.TrimSpace(src), modelName) {
			return strings.TrimSpace(target)
		}
	}
	modelLower := strings.ToLower(strings.TrimSpace(modelName))
	bestPrefixLen := -1
	bestSrc := ""
	bestTarget := ""
	for src, target := range mapping {
		trimmedSrc := strings.TrimSpace(src)
		prefix := strings.TrimSuffix(trimmedSrc, "*")
		isWild := strings.HasSuffix(trimmedSrc, "*")
		if !isWild {
			continue
		}
		trimmedTarget := strings.TrimSpace(target)
		if trimmedTarget == "" {
			continue
		}
		if strings.HasPrefix(modelLower, strings.ToLower(prefix)) {
			if len(prefix) > bestPrefixLen || (len(prefix) == bestPrefixLen && (bestSrc == "" || trimmedSrc < bestSrc)) {
				bestPrefixLen = len(prefix)
				bestSrc = trimmedSrc
				bestTarget = trimmedTarget
			}
		}
	}
	return bestTarget
}
