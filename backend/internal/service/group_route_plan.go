package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"strconv"
	"strings"
	"time"
)

// Experimental policy adapted from kiss-kedaya/sub2api #633. It runs only AFTER
// the existing entitlement/model/protocol/rate gates, and never replays requests.
const SettingKeyAPIKeyGroupQualityRoutingEnabled = "api_key_group_quality_routing_enabled"

type RouteGroupBindingCache interface {
	GetRouteGroupBinding(context.Context, string) (string, error)
	SetRouteGroupBinding(context.Context, string, string, time.Duration) error
	DeleteRouteGroupBinding(context.Context, string, string) error
}

type routeGroupBindingProvider interface{ RouteGroupBindings() RouteGroupBindingCache }
type routeQualityPolicy interface{ APIKeyGroupQualityRoutingEnabled(context.Context) bool }
type groupRouteRequestKey struct{}

type GroupRouteRequest struct {
	FailoverSessionKind  string
	failoverAffinity     *groupFailoverAffinity
	session, scope       string
	PreserveOwner        bool
	bindings             RouteGroupBindingCache
	bindingKey, selected string
	groupID              int64
	model                string
}

// WithGroupRouteRequest uses only explicit conversation identity, never prompt
// contents, IP addresses or a shared fallback. Endpoint/tier isolate protocols.
func WithGroupRouteRequest(ctx context.Context, session, scope string) (context.Context, *GroupRouteRequest) {
	request := &GroupRouteRequest{session: session, scope: scope}
	return context.WithValue(ctx, groupRouteRequestKey{}, request), request
}

// ForgetOnFailure affects the next request only. Compare-delete cannot erase a
// newer concurrent choice for this session. No retries or billing changes here.
func (r *GroupRouteRequest) ForgetOnFailure(ctx context.Context) {
	if r == nil || r.bindings == nil || r.bindingKey == "" || r.selected == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 50*time.Millisecond)
	defer cancel()
	_ = r.bindings.DeleteRouteGroupBinding(ctx, r.bindingKey, r.selected)
}

func (s *APIKeyService) SetGroupRouteQualityCache(cache *GroupRouteQualityCache) {
	s.groupRouteQuality = cache
}
func (s *GatewayService) RouteGroupBindings() RouteGroupBindingCache {
	bindings, _ := s.cache.(RouteGroupBindingCache)
	return bindings
}

func routeBindingValue(c apiKeyGroupCandidate) string {
	// Re-evaluate after effective multiplier or group policy changes. This is a
	// routing hint, never a price quote; billing always resolves current pricing.
	return strconv.FormatInt(c.key.Group.ID, 10) + ":" + strconv.FormatFloat(c.rate, 'g', -1, 64) + ":" + strconv.FormatInt(c.key.Group.UpdatedAt.UnixNano(), 10)
}

func (s *APIKeyService) qualityRouteGroup(ctx context.Context, key *APIKey, candidates []apiKeyGroupCandidate, models []string, kind string) (*APIKey, bool, error) {
	request, _ := ctx.Value(groupRouteRequestKey{}).(*GroupRouteRequest)
	if request != nil && request.PreserveOwner {
		return nil, false, nil
	}
	policy, ok := s.groupPolicy.(routeQualityPolicy)
	// Media/tool ownership and model-less WS handshakes retain their old route.
	if !ok || kind != "token" || len(models) == 0 || models[0] == "" || !policy.APIKeyGroupQualityRoutingEnabled(ctx) {
		return nil, false, nil
	}
	// Bound the additional all-candidate scan. Saturated requests use the
	// existing cheaper-first path; never spawn one goroutine per candidate.
	if s.groupQualityActive.Add(1) > 8 {
		s.groupQualityActive.Add(-1)
		return nil, false, nil
	}
	defer s.groupQualityActive.Add(-1)
	probeCtx, cancelProbes := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancelProbes()
	quality := s.groupRouteQuality.Current(ctx)
	ready := make([]apiKeyGroupCandidate, 0, len(candidates))
	var lastErr error
	for i := range candidates {
		candidate := &candidates[i]
		if probeCtx.Err() != nil {
			return nil, false, nil
		}
		availability, err := s.groupRouter.ProbeAPIKeyGroup(probeCtx, candidate.key.Group, models[0], kind)
		candidate.probed, candidate.availability = true, availability
		if err != nil {
			lastErr = err
			continue
		}
		if !availability.Available {
			continue
		}
		ready = append(ready, *candidate)
	}
	if probeCtx.Err() != nil {
		return nil, false, nil
	}
	if len(ready) == 0 {
		return nil, true, lastErr
	}
	// Capacity precedes all scores, including sticky bindings.
	idle := false
	for _, c := range ready {
		idle = idle || !c.availability.Busy
	}
	eligible := ready[:0]
	for _, c := range ready {
		if !idle || !c.availability.Busy {
			eligible = append(eligible, c)
		}
	}
	ready = eligible
	minRate := math.Inf(1)
	for _, c := range ready {
		if !c.key.Group.IsSubscriptionType() && c.rate < minRate {
			minRate = c.rate
		}
	}
	ids := make([]int64, 0, len(ready))
	scores := map[int64]float64{}
	byID := map[int64]apiKeyGroupCandidate{}
	for _, c := range ready {
		id := c.key.Group.ID
		ids = append(ids, id)
		byID[id] = c
		success, cache, ttft := groupRouteQualityNeutralScore, groupRouteQualityNeutralScore, groupRouteQualityNeutralScore
		if q, known := quality[id].lookup(models[0]); known {
			success, cache = routeUnit(q.SuccessRate), routeUnit(q.CacheRate)
			if q.TTFTMs > 0 {
				ttft = routeUnit(1 - q.TTFTMs/groupRouteQualityTTFTTargetMs)
			}
		}
		cost := 0.5
		if !c.key.Group.IsSubscriptionType() {
			if c.rate == 0 {
				cost = 1
			} else {
				cost = routeUnit(minRate / c.rate)
			}
		}
		priority := 0.5
		for i, groupID := range key.ConfiguredGroupIDs() {
			if id == groupID {
				priority = 1 - float64(i)/float64(len(key.ConfiguredGroupIDs())-1)
				break
			}
		}
		scores[id] = 0.30*success + 0.20*cache + 0.10*ttft + 0.20*cost + 0.20*priority
	}
	order := rankRouteGroups(ids, scores)
	chosen := byID[order[0]]
	if request != nil && request.failoverAffinity == nil && request.session != "" && key.ID > 0 {
		if provider, ok := s.groupRouter.(routeGroupBindingProvider); ok {
			request.bindings = provider.RouteGroupBindings()
		}
		if request.bindings != nil {
			hash := sha256.Sum256([]byte(strconv.FormatInt(key.ID, 10) + "\x00" + models[0] + "\x00" + request.scope + "\x00" + request.session))
			request.bindingKey = hex.EncodeToString(hash[:])
			readCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			bound, err := request.bindings.GetRouteGroupBinding(readCtx, request.bindingKey)
			cancel()
			if err == nil {
				for _, c := range ready {
					if bound != routeBindingValue(c) {
						continue
					}
					q, known := quality[c.key.Group.ID].lookup(models[0])
					if !known || q.SuccessRate >= 0.5 {
						chosen = c
					}
				}
			}
			request.selected = routeBindingValue(chosen)
			request.groupID = chosen.key.Group.ID
			request.model = models[0]
		}
	}
	return chosen.key, true, nil
}

func routeUnit(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0.5
	}
	return math.Max(0, math.Min(1, value))
}

// ConfirmGroupRouteServed is called only by successful forwarding paths. Partial
// usage/error settlement must never create affinity, nor may a fallback group
// bind the originally selected (but unserved) group.
func ConfirmGroupRouteServed(ctx context.Context, key *APIKey, requestedModel ...string) {
	request, _ := ctx.Value(groupRouteRequestKey{}).(*GroupRouteRequest)
	if request == nil || request.bindings == nil || request.bindingKey == "" || key == nil || key.GroupID == nil || *key.GroupID != request.groupID || ctx.Err() != nil {
		return
	}
	// WS frames may change model without changing the admitted group. Only an
	// actual turn for the handshake model may establish that model's binding.
	if strings.Contains(request.scope, ":GET:") && (len(requestedModel) == 0 || requestedModel[0] != request.model) {
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_ = request.bindings.SetRouteGroupBinding(writeCtx, request.bindingKey, request.selected, time.Hour)
}
