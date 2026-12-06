package service

import "strings"

// Channel pricing is not permission to route a model. Preserve standalone
// DeepSeek tool/file billing labels: those endpoints have no model parameter.
func plazaChannelModelAllowed(accounts []Account, group *Group, channel *Channel, model SupportedModel) bool {
	if model.Platform == PlatformDeepseek && (strings.HasPrefix(model.Name, "deepseek-tools-") || strings.HasPrefix(model.Name, "deepseek-files-")) {
		return true
	}
	target := channelMappedTargetForPlaza(channel, model.Platform, model.Name)
	if target == "" {
		target = model.Name
	}
	for i := range accounts {
		account := &accounts[i]
		if !account.IsSchedulable() {
			continue
		}
		if account.Platform != model.Platform && (!mixedListingAccountAllowed(model.Platform, account) || !mixedListingModelAllowed(model.Platform, target)) {
			continue
		}
		if account.IsModelSupportedInGroup(&group.ID, target) {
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
