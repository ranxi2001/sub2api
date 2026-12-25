package service

func (s *defaultOpenAIAccountScheduler) shouldEscapeStickyForRequest(req OpenAIAccountScheduleRequest, id int64, cfg openAIStickyEscapeConfig, selected ...*Account) (string, float64, float64, bool) {
	if len(selected) > 0 && selected[0] != nil && selected[0].getExtraInt("upstream_pool_id") > 0 {
		if !cfg.enabled || s.stats == nil || req.DisableStickyEscape || req.EncryptedReasoning || priorityLatencyOwnershipBound(req) {
			return "", 0, 0, false
		}
		rate, ttft, hasTTFT := s.stats.poolRouteMetrics(req, selected[0])
		if hasTTFT && ttft > cfg.ttftMs {
			return "ttft", rate, ttft, true
		}
		if rate > cfg.errorRate {
			return "error_rate", rate, ttft, true
		}
		return "", rate, ttft, false
	}
	if s.service != nil {
		priority := s.service.prioritySchedulingRuntimeConfig()
		if req.Platform == PlatformOpenAI && req.UseUpstreamTokenCost && req.RequiredImageCapability == "" && priorityApplies(priority, req) {
			if !cfg.enabled || priorityLatencyOwnershipBound(req) || req.DisableStickyEscape || req.EncryptedReasoning {
				return "", 0, 0, false
			}
			history := s.service.priorityHistory(req, priority, []openAIAccountCandidateScore{{account: &Account{ID: id}}})
			if metrics := history.signals[id].Performance; metrics != nil && priority.ErrorRateWeight > 0 {
				if rate := priorityErrorRate(priority, metrics); rate != nil && *rate > cfg.errorRate {
					return "error_rate", *rate, 0, true
				}
			}
			// Average TTFT admission/escape is already handled by the shared
			// priority path; never substitute independent attempt/EWMA evidence.
			return "", 0, 0, false
		}
	}
	if len(selected) > 0 && (!req.ObservationEffortScoped || !recordsPriorityAttempts(selected[0])) {
		return s.shouldEscapeStickyAccount(selected[0], req, cfg)
	}
	if !cfg.enabled || s.stats == nil {
		return "", 0, 0, false
	}
	e := s.stats.attempts.snapshot(priorityRequestAttemptKey(req, id), s.stats.currentTime(), 10, 5)
	if e.LatencySamples >= 5 {
		ttft := e.LatencyTotalMS / float64(e.LatencySamples)
		if ttft > cfg.ttftMs {
			return "ttft", e.SmoothedRate, ttft, true
		}
	}
	if e.Successes+e.Failures >= 5 && e.SmoothedRate > cfg.errorRate {
		return "error_rate", e.SmoothedRate, 0, true
	}
	return "", 0, 0, false
}

// Never fall back to other models or reasoning modes on cold start.
func (s *openAIAccountRuntimeStats) poolRouteMetrics(req OpenAIAccountScheduleRequest, a *Account) (rate, ttft float64, hasTTFT bool) {
	key := priorityAttemptKey{poolProtocol: upstreamRouteSampleProtocol(a, req.RequestedModel), accountID: a.ID, model: a.GetMappedModel(req.RequestedModel), endpoint: req.InboundEndpoint, effort: req.UpstreamEffort}
	if req.GroupID != nil {
		key.hasGroup = true
		key.groupID = *req.GroupID
	}
	settings := poolSchedulingFor(a)
	e := s.upstreamAttempts.snapshot(key, s.currentTime(), settings.WindowMinutes, settings.MinSamples)
	if e.Successes+e.Failures >= int64(settings.MinSamples) {
		rate = e.SmoothedRate
	}
	if e.LatencySamples >= int64(settings.MinSamples) {
		ttft = e.LatencyTotalMS / float64(e.LatencySamples)
		hasTTFT = true
	}
	return
}
