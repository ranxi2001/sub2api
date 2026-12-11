package service

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	// SubsiteDNSVerifyTXTPrefix is the DNS TXT record prefix checked to verify
	// domain ownership before issuing On-Demand TLS certificates.
	SubsiteDNSVerifyTXTPrefix    = "_sub2api-verification."
	subsiteDNSLookupTimeout      = 5 * time.Second
	subsiteDNSFallbackTimeout    = 3 * time.Second
	subsiteDNSFallbackDialWindow = 2 * time.Second
)

// subsiteFallbackDNSServers are well-known public anycast resolvers queried only
// when the host's default recursive resolver misses or serves stale NXDOMAIN /
// single-TXT RRset cache (e.g. DNSPod / Alibaba DNS propagation vs ISP cache).
var subsiteFallbackDNSServers = []string{
	"119.29.29.29:53",
	"223.5.5.5:53",
	"1.1.1.1:53",
	"8.8.8.8:53",
}

// SubsiteDNSResolver abstracts DNS TXT / CNAME lookups so ownership verification
// can be tested deterministically without external network calls.
type SubsiteDNSResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
}

type subsiteFallbackDNSResolver interface {
	LookupTXTFallback(ctx context.Context, name string) ([]string, error)
	LookupCNAMEFallback(ctx context.Context, host string) ([]string, error)
}

type subsiteIPDNSResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type subsiteFallbackIPDNSResolver interface {
	LookupIPAddrFallback(ctx context.Context, host string) ([]net.IPAddr, error)
}

type defaultSubsiteDNSResolver struct {
	resolver        *net.Resolver
	fallbackServers []string
}

// NewDefaultSubsiteDNSResolver returns the standard net.DefaultResolver wrapper
// with public-resolver fallback for stale recursive DNS cache resilience.
func NewDefaultSubsiteDNSResolver() SubsiteDNSResolver {
	return &defaultSubsiteDNSResolver{
		resolver:        net.DefaultResolver,
		fallbackServers: subsiteFallbackDNSServers,
	}
}

func ensureAbsoluteDNSName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.HasSuffix(trimmed, ".") {
		return trimmed
	}
	return trimmed + "."
}

func newSubsiteDirectDNSResolver(serverAddr string) *net.Resolver {
	dialer := &net.Dialer{Timeout: subsiteDNSFallbackDialWindow}
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, serverAddr)
		},
	}
}

func (r *defaultSubsiteDNSResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	fqdn := ensureAbsoluteDNSName(name)
	if r == nil || r.resolver == nil {
		return net.DefaultResolver.LookupTXT(ctx, fqdn)
	}
	return r.resolver.LookupTXT(ctx, fqdn)
}

func (r *defaultSubsiteDNSResolver) LookupCNAME(ctx context.Context, host string) (string, error) {
	fqdn := ensureAbsoluteDNSName(host)
	if r == nil || r.resolver == nil {
		return net.DefaultResolver.LookupCNAME(ctx, fqdn)
	}
	return r.resolver.LookupCNAME(ctx, fqdn)
}

func (r *defaultSubsiteDNSResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	fqdn := ensureAbsoluteDNSName(host)
	if r == nil || r.resolver == nil {
		return net.DefaultResolver.LookupIPAddr(ctx, fqdn)
	}
	return r.resolver.LookupIPAddr(ctx, fqdn)
}

func (r *defaultSubsiteDNSResolver) LookupTXTFallback(ctx context.Context, name string) ([]string, error) {
	if r == nil || len(r.fallbackServers) == 0 {
		return nil, nil
	}
	fqdn := ensureAbsoluteDNSName(name)
	fallbackCtx, cancel := context.WithTimeout(ctx, subsiteDNSFallbackTimeout)
	defer cancel()

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		merged   []string
		seen     = make(map[string]struct{})
		firstErr error
	)
	for _, srv := range r.fallbackServers {
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			recs, err := newSubsiteDirectDNSResolver(addr).LookupTXT(fallbackCtx, fqdn)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			for _, rec := range recs {
				if _, dup := seen[rec]; dup {
					continue
				}
				seen[rec] = struct{}{}
				merged = append(merged, rec)
			}
		}(srv)
	}
	wg.Wait()
	if len(merged) > 0 {
		return merged, nil
	}
	return nil, firstErr
}

func (r *defaultSubsiteDNSResolver) LookupCNAMEFallback(ctx context.Context, host string) ([]string, error) {
	if r == nil || len(r.fallbackServers) == 0 {
		return nil, nil
	}
	fqdn := ensureAbsoluteDNSName(host)
	fallbackCtx, cancel := context.WithTimeout(ctx, subsiteDNSFallbackTimeout)
	defer cancel()

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		merged   []string
		seen     = make(map[string]struct{})
		firstErr error
	)
	for _, srv := range r.fallbackServers {
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			cname, err := newSubsiteDirectDNSResolver(addr).LookupCNAME(fallbackCtx, fqdn)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			cname = strings.TrimSpace(cname)
			if cname == "" {
				return
			}
			if _, dup := seen[cname]; dup {
				return
			}
			seen[cname] = struct{}{}
			merged = append(merged, cname)
		}(srv)
	}
	wg.Wait()
	if len(merged) > 0 {
		return merged, nil
	}
	return nil, firstErr
}

func (r *defaultSubsiteDNSResolver) LookupIPAddrFallback(ctx context.Context, host string) ([]net.IPAddr, error) {
	if r == nil || len(r.fallbackServers) == 0 {
		return nil, nil
	}
	fqdn := ensureAbsoluteDNSName(host)
	fallbackCtx, cancel := context.WithTimeout(ctx, subsiteDNSFallbackTimeout)
	defer cancel()

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		merged   []net.IPAddr
		seen     = make(map[string]struct{})
		firstErr error
	)
	for _, srv := range r.fallbackServers {
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			addrs, err := newSubsiteDirectDNSResolver(addr).LookupIPAddr(fallbackCtx, fqdn)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			for _, a := range addrs {
				if a.IP == nil {
					continue
				}
				key := a.IP.String()
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
				merged = append(merged, a)
			}
		}(srv)
	}
	wg.Wait()
	if len(merged) > 0 {
		return merged, nil
	}
	return nil, firstErr
}

func isPublicUnicastIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		// Reject CGNAT 100.64.0.0/10 and benchmark/doc ranges.
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return false
		}
		if ip4[0] == 0 || ip4[0] >= 240 {
			return false
		}
	}
	return true
}

// extractPublicIPSet converts resolved addresses into a deduplicated set of
// public unicast IP strings. Fails closed (returns nil) if ANY resolved IP is
// non-public so mixed public+private/loopback A/AAAA records cannot pass.
func extractPublicIPSet(addrs []net.IPAddr) map[string]struct{} {
	if len(addrs) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(addrs))
	for _, a := range addrs {
		if a.IP == nil {
			continue
		}
		if !isPublicUnicastIP(a.IP) {
			return nil
		}
		ip := a.IP
		if ip4 := ip.To4(); ip4 != nil {
			ip = ip4
		}
		out[ip.String()] = struct{}{}
	}
	return out
}

func lookupSubsitePublicIPSet(ctx context.Context, resolver SubsiteDNSResolver, host string) map[string]struct{} {
	ipResolver, ok := resolver.(subsiteIPDNSResolver)
	if !ok || ipResolver == nil {
		return nil
	}
	fqdn := ensureAbsoluteDNSName(host)
	lookupCtx, cancel := context.WithTimeout(ctx, subsiteDNSLookupTimeout)
	addrs, err := ipResolver.LookupIPAddr(lookupCtx, fqdn)
	cancel()
	if err == nil && len(addrs) > 0 {
		return extractPublicIPSet(addrs)
	}
	if fb, ok := resolver.(subsiteFallbackIPDNSResolver); ok && fb != nil {
		if fbAddrs, fbErr := fb.LookupIPAddrFallback(ctx, fqdn); fbErr == nil {
			return extractPublicIPSet(fbAddrs)
		}
	}
	return nil
}

func ipSetIsNonEmptySubset(domainIPs, targetIPs map[string]struct{}) bool {
	if len(domainIPs) == 0 || len(targetIPs) == 0 {
		return false
	}
	for ip := range domainIPs {
		if _, ok := targetIPs[ip]; !ok {
			return false
		}
	}
	return true
}

// matchSubsiteDomainRoutingTarget checks whether normalizedDomain resolves to
// cnameTarget via CNAME (including canonical alias chains and public DNS fallback)
// or via direct public A/AAAA records (supporting apex domains and CNAME flattening)
// whose resolved public IPs are a non-empty subset of cnameTarget's public edge IPs.
func matchSubsiteDomainRoutingTarget(
	ctx context.Context,
	resolver SubsiteDNSResolver,
	normalizedDomain string,
	rawCnameTarget string,
) (method string, resolved string, matched bool) {
	cnameTarget := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawCnameTarget), "."))
	if cnameTarget == "" || normalizedDomain == "" {
		return "", "", false
	}
	if resolver == nil {
		resolver = NewDefaultSubsiteDNSResolver()
	}

	var targetCanonicals []string
	targetPrimaryChecked := false
	targetFallbackChecked := false
	addTargetCanonical := func(raw string) {
		c := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if c == "" || c == cnameTarget {
			return
		}
		for _, existing := range targetCanonicals {
			if existing == c {
				return
			}
		}
		targetCanonicals = append(targetCanonicals, c)
	}
	matchCNAME := func(candidate string, allowFallbackTarget bool) bool {
		if candidate == "" || candidate == normalizedDomain {
			return false
		}
		if candidate == cnameTarget {
			return true
		}
		if !targetPrimaryChecked {
			targetPrimaryChecked = true
			tCtx, tCancel := context.WithTimeout(ctx, subsiteDNSLookupTimeout)
			targetRaw, targetErr := resolver.LookupCNAME(tCtx, ensureAbsoluteDNSName(cnameTarget))
			tCancel()
			if targetErr == nil {
				addTargetCanonical(targetRaw)
			}
		}
		if len(targetCanonicals) == 0 && allowFallbackTarget && !targetFallbackChecked {
			targetFallbackChecked = true
			if fallback, ok := resolver.(subsiteFallbackDNSResolver); ok {
				fbCtx, fbCancel := context.WithTimeout(ctx, subsiteDNSLookupTimeout)
				fbTargets, fbErr := fallback.LookupCNAMEFallback(fbCtx, ensureAbsoluteDNSName(cnameTarget))
				fbCancel()
				if fbErr == nil {
					for _, rawTarget := range fbTargets {
						addTargetCanonical(rawTarget)
					}
				}
			}
		}
		for _, tc := range targetCanonicals {
			if candidate == tc {
				return true
			}
		}
		return false
	}

	lookupCtx, cancel := context.WithTimeout(ctx, subsiteDNSLookupTimeout)
	rawCname, lookupErr := resolver.LookupCNAME(lookupCtx, ensureAbsoluteDNSName(normalizedDomain))
	cancel()
	resolvedCname := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawCname), "."))
	if lookupErr == nil && matchCNAME(resolvedCname, false) {
		return "cname", resolvedCname, true
	}

	if fallback, ok := resolver.(subsiteFallbackDNSResolver); ok {
		if fbCnames, fbErr := fallback.LookupCNAMEFallback(ctx, ensureAbsoluteDNSName(normalizedDomain)); fbErr == nil {
			for _, raw := range fbCnames {
				cand := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
				if cand == "" || cand == normalizedDomain {
					continue
				}
				if resolvedCname == "" || resolvedCname == normalizedDomain {
					resolvedCname = cand
				}
				if matchCNAME(cand, true) {
					return "cname", cand, true
				}
			}
		}
	}

	// Apex / CNAME-flattening fallback: accept direct public A/AAAA records only
	// when every resolved public IP belongs to the platform edge target's IP set.
	targetIPs := lookupSubsitePublicIPSet(ctx, resolver, cnameTarget)
	if len(targetIPs) > 0 {
		domainIPs := lookupSubsitePublicIPSet(ctx, resolver, normalizedDomain)
		if ipSetIsNonEmptySubset(domainIPs, targetIPs) {
			return "a_record", cnameTarget, true
		}
	}

	if resolvedCname == normalizedDomain {
		resolvedCname = ""
	}
	return "", resolvedCname, false
}

func trimSubsiteTXTQuotes(s string) string {
	s = strings.TrimSpace(s)
	for len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') || (first == '`' && last == '`') {
			s = strings.TrimSpace(s[1 : len(s)-1])
			continue
		}
		break
	}
	return s
}

func matchSubsiteVerifyTXTToken(rawCandidate, token string) bool {
	val := trimSubsiteTXTQuotes(rawCandidate)
	if val == "" {
		return false
	}
	if val == token {
		return true
	}
	const prefix = "kedaya-verify="
	if len(val) > len(prefix) && strings.EqualFold(val[:len(prefix)], prefix) {
		return trimSubsiteTXTQuotes(val[len(prefix):]) == token
	}
	return false
}

// matchSubsiteVerifyTXTRecord checks a single TXT RR string against expectedToken,
// tolerating surrounding quotes and multiple space/semicolon/comma/newline-delimited
// verification entries inside one record alongside multiple separate TXT records.
func matchSubsiteVerifyTXTRecord(record, token string) bool {
	trimmed := trimSubsiteTXTQuotes(record)
	if matchSubsiteVerifyTXTToken(trimmed, token) {
		return true
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		switch r {
		case ' ', '\t', '\r', '\n', ';', ',':
			return true
		default:
			return false
		}
	})
	for _, part := range parts {
		if matchSubsiteVerifyTXTToken(part, token) {
			return true
		}
	}
	return false
}

func recordsContainSubsiteVerifyToken(records []string, token string) bool {
	for _, rec := range records {
		if matchSubsiteVerifyTXTRecord(rec, token) {
			return true
		}
	}
	return false
}

// VerifySubsiteDomainDNS verifies that domain points to expectedCnameTarget via
// CNAME (or direct public A/AAAA records matching expectedCnameTarget's edge IPs
// for apex domains / CNAME flattening), eliminating mandatory TXT setup.
// For backwards compatibility with existing TXT-verified domains (or when no
// CNAME target is configured), it falls back to verifying _kedaya-verify.<domain>.
// Always queries absolute FQDNs with trailing dots and public-resolver fallbacks.
func VerifySubsiteDomainDNS(
	ctx context.Context,
	resolver SubsiteDNSResolver,
	domain string,
	expectedToken string,
	expectedCnameTarget string,
) (method string, verified bool, err error) {
	normalizedDomain, normErr := NormalizeSubsiteDomain(domain)
	if normErr != nil {
		return "", false, normErr
	}
	if resolver == nil {
		resolver = NewDefaultSubsiteDNSResolver()
	}

	// 1. Primary path (TXT-free): verify CNAME or apex A/AAAA points to expectedCnameTarget.
	if cnameTarget := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(expectedCnameTarget), ".")); cnameTarget != "" {
		if m, _, ok := matchSubsiteDomainRoutingTarget(ctx, resolver, normalizedDomain, cnameTarget); ok {
			return m, true, nil
		}
	}

	// 2. Legacy / fallback path: accept existing _kedaya-verify.<domain> TXT record if present.
	token := strings.TrimSpace(expectedToken)
	if token == "" {
		return "", false, nil
	}

	lookupCtx, cancel := context.WithTimeout(ctx, subsiteDNSLookupTimeout)
	defer cancel()

	txtHost := ensureAbsoluteDNSName(SubsiteDNSVerifyTXTPrefix + normalizedDomain)
	records, txtErr := resolver.LookupTXT(lookupCtx, txtHost)
	if txtErr == nil && recordsContainSubsiteVerifyToken(records, token) {
		return "txt", true, nil
	}

	if fallback, ok := resolver.(subsiteFallbackDNSResolver); ok {
		if fbRecords, fbErr := fallback.LookupTXTFallback(ctx, txtHost); fbErr == nil {
			if recordsContainSubsiteVerifyToken(fbRecords, token) {
				return "txt", true, nil
			}
			return "", false, nil
		}
	}

	if txtErr != nil {
		return "", false, txtErr
	}
	return "", false, nil
}
