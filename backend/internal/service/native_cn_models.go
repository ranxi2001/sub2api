package service

// A relay key may list several providers. Native platform discovery must not
// expand one account into all those providers. Opaque IDs (e.g. deployment IDs
// or Hy4) remain usable when explicitly declared as mapping targets. Never
// normalize the returned ID: routing and billing require the original spelling.
func nativeCNScopedModelIDs(account *Account, models []string) []string {
	if account == nil {
		return models
	}
	switch account.Platform {
	case PlatformMiMo, PlatformDoubao, PlatformHunyuan:
	default:
		return models
	}
	explicit := make(map[string]bool)
	for _, target := range rawUpstreamModelMapping(account) {
		explicit[target] = true
	}
	out := make([]string, 0, len(models))
	for _, model := range models {
		platform, known := DetectModelPlatform(model)
		if explicit[model] || (known && platform == account.Platform) {
			out = append(out, model)
		}
	}
	return out
}
