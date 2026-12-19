package service

import "strings"

type plazaModelKey struct {
	platform string
	name     string
}

type plazaAccountCatalog struct {
	names     map[string]map[string]bool
	wildcards map[string][]Account
	upstream  map[plazaModelKey]string
}

// Enumerate each account separately: a mapped account must neither suppress
// another account's defaults nor borrow its group permissions.
func plazaAccountModels(group *Group, accounts []Account, trackUpstream bool) plazaAccountCatalog {
	catalog := plazaAccountCatalog{names: make(map[string]map[string]bool), wildcards: make(map[string][]Account)}
	if trackUpstream {
		catalog.upstream = make(map[plazaModelKey]string)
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
			if (names[id] && !trackUpstream) || !account.IsModelSupportedInGroup(&group.ID, id) {
				continue
			}
			names[id] = true
			if trackUpstream {
				key := plazaModelKey{platform, id}
				mapped := id
				if len(mapping) > 0 {
					mapped = account.GetMappedModel(id)
				}
				if prior, found := catalog.upstream[key]; found && prior != mapped {
					mapped = "" // No single upstream price applies to every route.
				}
				catalog.upstream[key] = mapped
			}
		}
	}
	return catalog
}

func (catalog plazaAccountCatalog) allows(group *Group, model plazaModelKey) bool {
	target := model.name
	if catalog.names[model.platform][target] {
		return true
	}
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
		if mappingSupportsRequestedModel(account.GetModelMapping(), target) && account.IsModelSupportedInGroup(&group.ID, target) {
			return true
		}
	}
	return false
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
