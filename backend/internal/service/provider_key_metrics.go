package service

// AggregateProviderKeyObservations chooses the lowest balance of the most
// broadly shared scope. Spend is reported only if every distinct key reported it.
func AggregateProviderKeyObservations(observations []*ProviderKeyObservation) (ProviderMetrics, bool) {
	var metrics ProviderMetrics
	var connected bool
	complete := len(observations) > 0
	var today float64
	spendCurrency := ""
	balanceScope := map[string]int{"wallet": 3, "subscription": 2, "key": 1}
	seen := make(map[string]bool)
	for _, observation := range observations {
		if observation == nil {
			complete = false
			continue
		}
		if observation.FailureReason == "" || observation.FailureReason == "wallet_hidden" || observation.Balance != nil {
			connected = true
		}
		if observation.Balance != nil && (metrics.Balance == nil ||
			balanceScope[observation.BalanceScope] > balanceScope[metrics.BalanceScope] ||
			(observation.BalanceScope == metrics.BalanceScope && observation.Currency == metrics.Currency && *observation.Balance < *metrics.Balance)) {
			metrics.Balance = observation.Balance
			metrics.BalanceScope = observation.BalanceScope
			metrics.Currency = observation.Currency
		}
		if observation.TodaySpend == nil {
			complete = false
			continue
		}
		if seen[observation.KeyDigest] {
			continue
		}
		seen[observation.KeyDigest] = true
		if spendCurrency == "" {
			spendCurrency = observation.Currency
		}
		if observation.Currency != spendCurrency {
			complete = false
		}
		today += *observation.TodaySpend
	}
	if complete && (metrics.Currency == "" || metrics.Currency == spendCurrency) {
		metrics.TodaySpend = &today
		if metrics.Currency == "" {
			metrics.Currency = spendCurrency
		}
	}
	return metrics, connected
}
