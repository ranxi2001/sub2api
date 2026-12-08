package config

// ResolveAstraDependencies retains WS anchors and own-ticket scheduling while
// ignoring retired cross-account cookie/ticket borrowing settings.
func ResolveAstraDependencies(value AstraRoutingSettings) (AstraRoutingSettings, error) {
	value.CookiePool = CodexGatewayPinConfig{}
	value.SchedulingGroupIDs = append([]int64(nil), value.SchedulingGroupIDs...)
	value.WSSession.AccountIDs = append([]int64(nil), value.WSSession.AccountIDs...)
	return value, value.Validate()
}
