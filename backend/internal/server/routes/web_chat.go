package routes

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const chatCookie = "__Host-sub2-chat"
const chatAssetCookie = "__Secure-sub2-chat-asset"

type chatCatalog interface {
	WebChatModels(context.Context, *service.Group) ([]string, error)
}

type chatKeyReader interface {
	GetByID(context.Context, int64) (*service.APIKey, error)
}

type chatSession struct {
	uid, key                     int64
	family                       string
	cookie, email, jwt, revision string
	host                         string
	token                        [32]byte
	expiry                       time.Time
}

// Single-process, short-lived grants. Only one workspace grant per user.
// A stale tab must never silently charge the newly selected key.
type chatBridge struct {
	ext        *chatExtensions
	mu         sync.Mutex
	grants     map[string]chatSession
	pending    map[*chatHandoff]struct{}
	webui      *url.URL
	transport  http.RoundTripper
	gateway    http.Handler
	models     []string
	policy     func(context.Context, int64) (chatPolicy, error)
	secret     string
	secretFile string
	choices    func(context.Context, chatSession) ([]chatChoice, error)
	keys       chatKeyReader
}

func chatOrigin(value string) *url.URL {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil
	}
	u.Path = ""
	return u
}

func RegisterWebChat(v1 *gin.RouterGroup, gateway *gin.Engine, keys *service.APIKeyService, jwt middleware.JWTAuthMiddleware, settings *service.SettingService, limiter *middleware.PanelRateLimiter, catalog chatCatalog, stores ...ChatStorage) func(int64) {
	b := &chatBridge{ext: chatConfig(stores),
		keys: keys, grants: make(map[string]chatSession),
		webui:      chatOrigin(os.Getenv("WEB_CHAT_OPEN_WEBUI_ORIGIN")),
		gateway:    gateway,
		secret:     strings.TrimSpace(os.Getenv("WEB_CHAT_PROVIDER_SECRET")),
		secretFile: os.Getenv("WEB_CHAT_PROVIDER_FILE"),
	}
	if socket := os.Getenv("WEB_CHAT_SOCKET"); socket != "" {
		b.transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
		}}
	}
	b.policy = func(ctx context.Context, uid int64) (chatPolicy, error) {
		groups, err := keys.GetAvailableGroups(ctx, uid)
		if err != nil {
			return chatPolicy{}, err
		}
		rates, err := keys.GetUserGroupRates(ctx, uid)
		if err != nil {
			return chatPolicy{}, err
		}
		for i := range groups {
			if rate, ok := rates[groups[i].ID]; ok && rate >= 0 {
				groups[i].RateMultiplier = rate
			}
		}
		denied, err := keys.GetUserGroupDeniedModels(ctx, uid)
		if err != nil {
			return chatPolicy{}, err
		}
		penalty, err := keys.SecurityPenaltyConfig(ctx)
		if err != nil {
			return chatPolicy{}, err
		}
		if penalty.Applies(uid) && !penalty.ObserveOnly && penalty.Policy == "session_route_then_block" && penalty.TargetGroupID != nil {
			groups = slices.DeleteFunc(groups, func(g service.Group) bool { return g.ID == *penalty.TargetGroupID })
		}
		multi, err := settings.APIKeyMultiGroupEnabled(ctx)
		return chatPolicy{groups: groups, denied: denied, multi: multi, catalog: catalog, ctx: ctx, cache: map[int64][]string{}}, err
	}

	for _, name := range strings.Split(os.Getenv("WEB_CHAT_MODELS"), ",") {
		if id := strings.TrimSpace(name); id != "" {
			b.models = append(b.models, id)
		}
	}
	enabled := os.Getenv("WEB_CHAT_ENABLED") == "true" && b.webui != nil && gateway != nil && catalog != nil && (len(b.secret) >= 32 || b.secretFile != "")
	chat := v1.Group("/web-chat")
	auth := []gin.HandlerFunc{gin.HandlerFunc(jwt), middleware.BackendModeUserGuard(settings)}
	chat.GET("/status", auth[0], auth[1], limiter.Global(), func(c *gin.Context) { response.Success(c, gin.H{"enabled": enabled}) })
	if !enabled {
		return nil
	}
	b.ext.create = keys.Create
	if b.ext.remember || b.ext.mode != "manual" {
		chat.POST("/route", b.workspace, auth[0], auth[1], limiter.Global(), limiter.Heavy(), b.confirm)
	}
	if b.ext.extended {
		chat.POST("/device-logout", limiter.Global(), b.conditionalLogout)
	}
	v1.Use(b.revokeOnLogout)
	for _, prefix := range []string{"/chat/api/*path", "/chat/ws/*path"} {
		gateway.Any(prefix, b.proxyAuth, auth[0], auth[1], b.serveWorkspace)
	}
	b.choices = func(ctx context.Context, session chatSession) ([]chatChoice, error) {
		policy, err := b.policy(ctx, session.uid)
		if err != nil {
			return nil, err
		}
		choices := []chatChoice{}
		if session.key != 0 {
			k, err := keys.GetByID(ctx, session.key)
			if err == nil && k != nil && k.ID == session.key && (!b.ext.media || !isMediaKey(k)) {
				choices = append(choices, policy.options(k, session.uid, b.models)...)
			}
		} else {
			for page := 1; ; page++ {
				const size = 100
				rows, result, err := keys.List(ctx, session.uid, pagination.PaginationParams{Page: page, PageSize: size, SortBy: "id", SortOrder: "asc"}, service.APIKeyListFilters{Status: service.StatusActive})
				if err != nil {
					return nil, err
				}
				for i := range rows {
					if b.ext.media && isMediaKey(&rows[i]) {
						continue
					}
					if b.ext.mode == "auto" && (rows[i].GroupID == nil || !dedicated(&rows[i], *rows[i].GroupID)) {
						continue
					}
					choices = append(choices, policy.options(&rows[i], session.uid, b.models)...)
				}
				if len(rows) == 0 || int64(page*size) >= result.Total {
					break
				}
			}
		}
		if session.key == 0 {
			choices = b.ext.proposals(policy, session.uid, b.models, choices)
		}
		sortChatChoices(choices)
		return choices, nil
	}
	loadChoices := func(c *gin.Context) {
		session, ok := currentChatSession(c)
		if !ok {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		choices, err := b.choices(c.Request.Context(), session)
		if err != nil {
			c.AbortWithStatus(503)
			return
		}
		c.Header("Cache-Control", "no-store")
		if c.FullPath() == "/api/v1/web-chat/v1/models" {
			seen := map[string]bool{}
			data := []gin.H{}
			for _, choice := range choices {
				for _, id := range choice.Models {
					if !seen[id] {
						data = append(data, gin.H{"id": id, "object": "model", "owned_by": "sub2api"})
						seen[id] = true
					}
				}
			}
			c.JSON(200, gin.H{"object": "list", "data": data})
			return
		}
		data := gin.H{"choices": choices, "revision": session.revision}
		if b.ext.remember {
			groups, err := b.remembered(c.Request.Context(), session, choices)
			if err != nil {
				c.AbortWithStatus(503)
				return
			}
			data["remembered_groups"] = groups
		}
		response.Success(c, data)
	}
	chat.GET("/options", b.workspace, auth[0], auth[1], limiter.Global(), func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		session, found := currentChatSession(c)
		if !ok || !found || subject.UserID != session.uid {
			c.AbortWithStatus(403)
			return
		}
		loadChoices(c)
	})
	chat.POST("/logout", b.workspace, b.logout)
	chat.POST("/session", auth[0], auth[1], limiter.Global(), limiter.Heavy(), b.start)
	chat.POST("/v1/chat/completions", b.provider, b.forward)
	chat.GET("/v1/models", b.provider, loadChoices)
	b.registerMedia(chat, keys)
	return b.revokeAccount
}

func usableChatKey(k *service.APIKey, uid int64) bool {
	return k != nil && k.UserID == uid && k.TeamID == nil && k.Key != "" && !strings.HasPrefix(k.Key, "app:") && !strings.HasPrefix(k.Key, "sk-app.") &&
		k.IsActive() && !k.IsExpired() && !k.IsQuotaExhausted() && (k.GroupID != nil || len(k.GroupIDs) > 0) && len(k.IPWhitelist) == 0 && len(k.IPBlacklist) == 0
}

func (b *chatBridge) start(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	var req map[string]json.RawMessage
	var keyID int64
	if !ok || c.ShouldBindJSON(&req) != nil || req == nil || len(req) > 1 {
		c.AbortWithStatus(400)
		return
	}
	handoff := b.beginHandoff(subject.UserID, c.GetString(middleware.ContextKeySessionID))
	defer b.finishHandoff(handoff)
	if len(req) == 1 {
		if json.Unmarshal(req["key_id"], &keyID) != nil || keyID <= 0 {
			c.AbortWithStatus(400)
			return
		}
		k, err := b.keys.GetByID(c.Request.Context(), keyID)
		if err != nil || !usableChatKey(k, subject.UserID) || k.ID != keyID {
			c.AbortWithStatus(403)
			return
		}
	}
	s := chatSession{
		uid: subject.UserID, key: keyID, host: c.Request.Host, family: handoff.family,
		email: b.identity(subject.UserID, keyID),
		jwt:   c.GetHeader("Authorization"), cookie: rand.Text(), revision: rand.Text(),
	}
	token, err := b.signIn(c.Request.Context(), s.email)
	if err != nil {
		c.AbortWithStatus(502)
		return
	}
	result := gin.H{"token": token, "owner": s.uid, "key_id": s.key, "revision": s.revision}
	maxAge := 1200
	if b.ext != nil && b.ext.extended {
		ref, valid := b.ext.issue(c, s)
		if !valid {
			return
		}
		result["logout_ref"] = ref
		maxAge = 28 * 86400
	}
	s.token = sha256.Sum256([]byte(token))
	s.expiry = time.Now().Add(20 * time.Minute)
	previous, _ := c.Cookie(chatCookie)
	b.mu.Lock()
	if handoff.revoked {
		b.mu.Unlock()
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	for id, old := range b.grants {
		if old.uid == s.uid || previous == id || !old.expiry.After(time.Now()) {
			delete(b.grants, id)
		}
	}
	b.grants[s.cookie] = s
	id := s.cookie
	time.AfterFunc(time.Until(s.expiry), func() { b.mu.Lock(); delete(b.grants, id); b.mu.Unlock() })
	b.mu.Unlock()
	if previous != "" && b.ext != nil && b.ext.extended {
		b.ext.Redis.Del(c.Request.Context(), deviceKey(previous))
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: chatCookie, Value: s.cookie, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/", MaxAge: maxAge})
	// Image tags cannot attach an Authorization header. Scope their credential
	// to workspace APIs and require its digest to match the current grant.
	http.SetCookie(c.Writer, &http.Cookie{Name: chatAssetCookie, Value: token, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/chat/api/v1/", MaxAge: 1200})
	c.Header("Cache-Control", "no-store")
	response.Success(c, result)
}

func (b *chatBridge) signIn(ctx context.Context, email string) (string, error) {
	client := http.Client{Transport: b.transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	data, _ := json.Marshal(map[string]string{"email": email, "password": rand.Text()})
	req, err := http.NewRequestWithContext(ctx, "POST", b.webui.String()+"/api/v1/auths/signin", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sub2-Email", email)
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	var user struct{ Token, Email, Role string }
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&user) != nil || user.Email != email || user.Role != "user" || user.Token == "" {
		return "", fmt.Errorf("web chat sign-in denied")
	}
	return user.Token, nil
}

func (b *chatBridge) workspace(c *gin.Context) { b.authorize(c, true) }

func (b *chatBridge) authorize(c *gin.Context, requireToken bool) {
	cookie, _ := c.Cookie(chatCookie)
	b.mu.Lock()
	s, ok := b.grants[cookie]
	b.mu.Unlock()
	header := c.GetHeader("Authorization")
	if !ok || !s.expiry.After(time.Now()) || (requireToken && !strings.HasPrefix(header, "Bearer ")) || (header != "" && sha256.Sum256([]byte(strings.TrimPrefix(header, "Bearer "))) != s.token) {
		c.AbortWithStatus(403)
		return
	}
	if b.ext != nil && b.ext.extended {
		active, err := b.ext.Families.WebChatSessionActive(c.Request.Context(), s.uid, s.family)
		if err != nil {
			c.AbortWithStatus(503)
			return
		}
		if !active {
			c.AbortWithStatus(401)
			return
		}
	}
	c.Set("web-chat", s)
	c.Set("workspace-auth", header)
	c.Request.Header.Set("Authorization", s.jwt)
}

func (b *chatBridge) trusted(c *gin.Context) bool {
	secret := b.secret
	if b.secretFile != "" {
		data, err := os.ReadFile(b.secretFile)
		if err != nil {
			return false
		}
		secret = strings.TrimSpace(string(data))
		if len(secret) < 32 {
			return false
		}
	}
	return secret != "" && subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte("Bearer "+secret)) == 1
}

func (b *chatBridge) provider(c *gin.Context) {
	if !b.trusted(c) {
		c.AbortWithStatus(403)
		return
	}
	email := c.GetHeader("X-OpenWebUI-User-Email")
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.grants {
		if s.email == email && s.expiry.After(time.Now()) {
			c.Set("web-chat", s)
			c.Request.Header.Del("Authorization")
			return
		}
	}
	c.AbortWithStatus(403)
}

type chatPolicy struct {
	catalog chatCatalog
	ctx     context.Context
	cache   map[int64][]string
	groups  []service.Group
	denied  map[int64][]string
	multi   bool
}

type chatChoice struct {
	KeyID   int64    `json:"key_id"`
	Key     string   `json:"key_name"`
	GroupID int64    `json:"group_id"`
	Group   string   `json:"group_name"`
	Rate    float64  `json:"rate_multiplier"`
	Models  []string `json:"models"`
}

func (p chatPolicy) options(k *service.APIKey, uid int64, models []string) []chatChoice {
	if !usableChatKey(k, uid) {
		return nil
	}
	var choices []chatChoice
	for i := range p.groups {
		g := &p.groups[i]
		if !g.IsActive() || g.CodexCLIOnly || !g.AcceptsAPIFormat(service.APIProtocolChatCompletions) {
			continue
		}
		if !slices.Contains(k.ConfiguredGroupIDs(), g.ID) || (!p.multi && (k.GroupID == nil || *k.GroupID != g.ID)) {
			continue
		}
		option := chatChoice{KeyID: k.ID, Key: k.Name, GroupID: g.ID, Group: g.Name, Rate: g.RateMultiplier}
		ids := models
		if p.catalog != nil {
			groupModels, ok := p.cache[g.ID]
			if !ok {
				var err error
				groupModels, err = p.catalog.WebChatModels(p.ctx, g)
				if err != nil {
					groupModels = nil
				}
				p.cache[g.ID] = groupModels
			}
			ids = groupModels
		}
		seen := make(map[string]bool)
		for _, model := range ids {
			if !webChatTextModel(model) || seen[model] || !webChatTextModel(service.MapAPIKeyModel(k, model)) {
				continue
			}
			seen[model] = true
			if len(models) > 0 && !slices.Contains(models, model) {
				continue
			}
			candidates := service.APIKeyModelCandidates(k, []string{model})
			if service.FirstUserGroupDeniedModel(p.denied[g.ID], candidates) == "" && g.ModelAllowlist.Allows(model) && g.ModelAllowlist.Allows(service.MapAPIKeyModel(k, model)) {
				option.Models = append(option.Models, model)
			}
		}
		if len(option.Models) > 0 {
			choices = append(choices, option)
		}
	}
	return choices
}

// The selection belongs to this message, not to a mutable "current group".
// Open WebUI passes it through as a top-level field and never gets a gateway key.
func (b *chatBridge) forward(c *gin.Context) {
	s, found := currentChatSession(c)
	if !found {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	var body map[string]json.RawMessage
	var route chatSelection
	var model string
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<20)
	if c.ShouldBindJSON(&body) != nil || json.Unmarshal(body["model"], &model) != nil ||
		json.Unmarshal(body["sub2_route"], &route) != nil || route.KeyID <= 0 || route.GroupID <= 0 ||
		model == "" || route.Model != model || route.Revision != s.revision || (s.key != 0 && s.key != route.KeyID) {
		c.AbortWithStatusJSON(403, gin.H{"error": gin.H{"message": "Select an authorized group and model in the workspace."}})
		return
	}
	k, err := b.keys.GetByID(c.Request.Context(), route.KeyID)
	if err != nil || !usableChatKey(k, s.uid) || k.ID != route.KeyID {
		c.AbortWithStatus(403)
		return
	}
	policy, err := b.policy(c.Request.Context(), s.uid)
	if err != nil {
		c.AbortWithStatus(503)
		return
	}
	allowed := slices.ContainsFunc(policy.options(k, s.uid, b.models), route.matches)
	if b.ext != nil && b.ext.media && isMediaKey(k) {
		allowed = false
	}
	if b.ext != nil && b.ext.mode == "auto" && s.key == 0 && !dedicated(k, route.GroupID) {
		allowed = false
	}
	if !allowed {
		c.AbortWithStatus(403)
		return
	}
	delete(body, "sub2_route")
	payload, err := json.Marshal(body)
	if err != nil {
		c.AbortWithStatus(400)
		return
	}
	b.mu.Lock()
	current, ok := b.grants[s.cookie]
	b.mu.Unlock()
	if !ok || current.revision != s.revision || !s.expiry.After(time.Now()) {
		c.AbortWithStatus(403)
		return
	}
	ctx := middleware.WithWebChatGroup(c.Request.Context(), s.uid, k.ID, route.GroupID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		c.AbortWithStatus(500)
		return
	}
	req.Host = s.host
	req.RemoteAddr = c.Request.RemoteAddr
	req.RequestURI = req.URL.Path
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+k.Key)
	b.gateway.ServeHTTP(c.Writer, req)
}

// Preserve the legacy bridge's model/group ordering without picking a key.
// A user's zero-cost group is a valid explicit price override.
func sortChatChoices(choices []chatChoice) {
	slices.SortFunc(choices, func(a, b chatChoice) int {
		return cmp.Or(cmp.Compare(a.Rate, b.Rate), cmp.Compare(a.GroupID, b.GroupID), cmp.Compare(a.KeyID, b.KeyID))
	})
}

// Standalone media models and globs cannot be submitted as text models.
// Retirement dates remain under the deployment's own catalogue policy.
func webChatTextModel(id string) bool {
	name := strings.ToLower(strings.TrimSpace(id))
	if name == "" || strings.Contains(name, "*") || name == "grok-imagine" || name == "grok-imagine-edit" {
		return false
	}
	for _, prefix := range []string{
		"seedance-", "wan3", "wan2", "vidu-", "muse-video", "muse-podcast",
		"minimax-h3", "omni-v2v", "omni-fast", "gemini-omni-",
		"grok-imagine-video", "grok-imagine-image", "gpt-image-", "dall-e-",
		"flux-", "midjourney", "ideogram", "nano-banana",
	} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

func currentChatSession(c *gin.Context) (chatSession, bool) {
	value, _ := c.Get("web-chat")
	session, ok := value.(chatSession)
	return session, ok && session.uid > 0
}
