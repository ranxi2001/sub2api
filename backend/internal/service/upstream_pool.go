package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
)

type UpstreamPool struct {
	Scheduling   *PoolScheduling `json:"scheduling,omitempty"`
	InUse        *int            `json:"in_use"`
	ID           int64           `json:"id"`
	Revision     int64           `json:"revision"`
	Name         string          `json:"name"`
	Kind         string          `json:"kind"`
	BaseURL      string          `json:"base_url"`
	ProviderID   int64           `json:"provider_id,omitempty"`
	Concurrency  int             `json:"concurrency"`
	CostFirst    bool            `json:"cost_first"`
	UseGroupRate bool            `json:"use_group_rate"`
	AutoSync     bool            `json:"auto_sync"`
	LastSync     *time.Time      `json:"last_sync,omitempty"`
	Lines        []UpstreamLine  `json:"lines"`
}
type PoolObservedGroup struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	Platform string  `json:"platform"`
	Rate     float64 `json:"rate"`
}
type UpstreamLine struct {
	ModelRoutes       []PoolModelRoute    `json:"model_routes,omitempty"`
	InitialModels     []string            `json:"-"`
	ObservedGroups    []PoolObservedGroup `json:"observed_groups,omitempty"`
	CanProbe          bool                `json:"can_probe"`
	CanTrace          bool                `json:"can_trace"`
	AccountID         int64               `json:"account_id"`
	Name              string              `json:"name"`
	Platform          string              `json:"platform"`
	GroupIDs          []int64             `json:"group_ids"`
	RemoteGroup       string              `json:"remote_group"`
	RemoteID          string              `json:"remote_id,omitempty"`
	RemoteDescription string              `json:"remote_description,omitempty"`
	ProviderKeyID     string              `json:"provider_key_id,omitempty"`
	Concurrency       int                 `json:"concurrency"`
	InUse             int                 `json:"in_use"`
	ModelCosts        map[string]float64  `json:"model_costs"`
	RateSource        string              `json:"rate_source,omitempty"`
	RateAt            *time.Time          `json:"rate_at,omitempty"`
	DefaultGroup      bool                `json:"default_group,omitempty"`
	ObservedRate      *float64            `json:"observed_rate,omitempty"`
	ObservedModels    []string            `json:"observed_models,omitempty"`
	SyncStatus        string              `json:"sync_status,omitempty"`
	SyncHistory       []PoolEvent         `json:"sync_history,omitempty"`
	Rule              *PoolQualityRule    `json:"rule,omitempty"`
	Health            PoolHealth          `json:"health"`
	// Never serialize import credentials, including idempotent responses.
	Secret     string         `json:"-"`
	Provenance map[string]any `json:"-"`
}
type PoolQualityRule struct {
	Enabled       bool    `json:"enabled"`
	GroupIDs      []int64 `json:"group_ids"`
	Model         string  `json:"model"`
	ControlEffort string  `json:"control_effort,omitempty"`
	TargetEffort  string  `json:"target_effort,omitempty"`
	Mode          string  `json:"mode"`
	Interval      int     `json:"interval_minutes"`
	Rest          int     `json:"rest_minutes"`
	Failures      int     `json:"failures"`
	Passes        int     `json:"passes"`
	DailyLimit    int     `json:"daily_limit"`
	TraceEnabled  bool    `json:"trace_enabled"`
	TraceModel    string  `json:"trace_model"`
	TraceInterval int     `json:"trace_interval_minutes"`
}
type PoolEvent struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`
	Detail string    `json:"detail"`
}
type PoolHealth struct {
	Status        string      `json:"status"`
	Detail        string      `json:"detail"`
	Isolated      bool        `json:"isolated"`
	Failures      int         `json:"failures"`
	Passes        int         `json:"passes"`
	CheckedAt     *time.Time  `json:"checked_at,omitempty"`
	NextAt        *time.Time  `json:"next_at,omitempty"`
	RestUntil     *time.Time  `json:"rest_until,omitempty"`
	NextTrace     *time.Time  `json:"next_trace,omitempty"`
	Trace         string      `json:"trace,omitempty"`
	Day           string      `json:"day,omitempty"`
	RequestsToday int         `json:"requests_today"`
	History       []PoolEvent `json:"history,omitempty"`
}
type poolRepo interface {
	UpstreamPoolTransaction(context.Context, func(context.Context) error) error
	SetUpstreamPoolFields(context.Context, int64, int64, map[string]any) error
	SetUpstreamPoolQuote(context.Context, int64, int64, map[string]any) error
}

func poolInvalid(msg string) error { return infraerrors.BadRequest("UPSTREAM_POOL_INVALID", msg) }
func (p *UpstreamPool) Line(id int64) *UpstreamLine {
	for i := range p.Lines {
		if p.Lines[i].AccountID == id {
			return &p.Lines[i]
		}
	}
	return nil
}
func (p *UpstreamPool) Validate() error {
	if p.Scheduling == nil {
		defaults := poolSchedulingDefaults()
		p.Scheduling = &defaults
	}
	if !p.Scheduling.valid() {
		return poolInvalid("调度阈值、估算用量或报价有效期无效")
	}
	p.Name = strings.TrimSpace(p.Name)
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return poolInvalid("上游地址无效")
	}
	if p.ID < 0 || p.ProviderID < 0 || p.Revision < 0 || p.Name == "" || len(p.Name) > 200 || (p.Kind != "new_api" && p.Kind != "sub2api") || p.Concurrency < 1 || p.Concurrency > 1000000 || len(p.Lines) > 100 || p.ID == 0 && len(p.Lines) == 0 {
		return poolInvalid("请检查名称、类型、共享并发和线路数量（最多 100 条）")
	}
	if p.Lines == nil {
		p.Lines = []UpstreamLine{}
	}
	ids := map[int64]bool{}
	for i := range p.Lines {
		l := &p.Lines[i]
		if err := validatePoolRoutes(l.ModelRoutes); err != nil {
			return err
		}
		l.Name = strings.TrimSpace(l.Name)
		if l.AccountID < 0 || l.AccountID > 0 && ids[l.AccountID] || len(l.RemoteGroup) > 1024 || len(l.ModelCosts) > 512 {
			return poolInvalid("线路重复或参数无效")
		}
		ids[l.AccountID] = true
		if l.AccountID == 0 {
			if l.Name == "" || len(l.Name) > 100 || l.Concurrency < 0 || l.Concurrency > 1000000 || !slices.Contains([]string{PlatformOpenAI, PlatformAnthropic, PlatformGateway}, l.Platform) {
				return poolInvalid("新线路名称、平台或并发无效")
			}
			if len(l.InitialModels) > 4096 {
				return poolInvalid("初始模型数量超过限制")
			}
			for _, m := range l.InitialModels {
				if m == "" || strings.TrimSpace(m) != m || len(m) > 180 || strings.ContainsAny(m, "*\r\n\x00") {
					return poolInvalid("初始模型白名单只接受明确的模型 ID")
				}
			}
			if l.Concurrency == 0 {
				l.Concurrency = p.Concurrency
			}
		}
		if l.ModelCosts == nil {
			l.ModelCosts = map[string]float64{}
		}
		for model, c := range l.ModelCosts {
			if strings.TrimSpace(model) != model || model == "" || len(model) > 180 || math.IsNaN(c) || c <= 0 || c > 1000000 {
				return poolInvalid("模型采购倍率必须为正数")
			}
		}
		if r := l.Rule; r != nil {
			control, target := poolRuleEfforts(r)
			if !poolValidEffort(control) || !poolValidEffort(target) || control == target {
				return poolInvalid("对照和目标推理档位无效或相同")
			}
			if !slices.Contains([]string{"observe", "persistent", "model"}, r.Mode) || r.Interval < 1 || r.Interval > 10080 || r.Rest < 0 || r.Rest > 10080 || r.Failures < 1 || r.Failures > 100 || r.Passes < 1 || r.Passes > 100 || r.DailyLimit < 1 || r.DailyLimit > 10000 || len(r.GroupIDs) > 200 || len(r.Model) > 180 || len(r.TraceModel) > 180 || r.TraceEnabled && (r.TraceInterval < 1 || r.TraceInterval > 43200 || strings.TrimSpace(r.TraceModel) == "") {
				return poolInvalid("检测规则的模式、间隔、阈值或预算无效")
			}
			for _, g := range r.GroupIDs {
				if g <= 0 {
					return poolInvalid("检测分组无效")
				}
			}
			slices.Sort(r.GroupIDs)
			r.GroupIDs = slices.Compact(r.GroupIDs)
		}
	}
	return nil
}

func (s *UpstreamBillingProbeService) Pools(ctx context.Context, id int64) ([]UpstreamPool, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("upstream pool storage unavailable")
	}
	query := "SELECT id,revision,config FROM upstream_pools WHERE ($1::bigint=0 OR id=$1) ORDER BY id"
	rows, err := s.db.QueryContext(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []UpstreamPool{}
	for rows.Next() {
		var raw []byte
		var p UpstreamPool
		var pid, rev int64
		if err = rows.Scan(&pid, &rev, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		p.ID, p.Revision = pid, rev
		result = append(result, p)
	}
	return result, rows.Err()
}
func (s *UpstreamBillingProbeService) Pool(ctx context.Context, id int64) (*UpstreamPool, error) {
	if id <= 0 {
		return nil, poolInvalid("上游账号 ID 无效")
	}
	ps, err := s.Pools(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(ps) != 1 {
		return nil, ErrUpstreamPoolConflict
	}
	return &ps[0], nil
}
func (s *UpstreamBillingProbeService) PopulatePool(ctx context.Context, p *UpstreamPool, slots *ConcurrencyService) error {
	ids := make([]int64, 0, len(p.Lines))
	for _, l := range p.Lines {
		ids = append(ids, l.AccountID)
	}
	if len(ids) == 0 {
		return nil
	}
	accounts, err := s.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return err
	}
	for _, a := range accounts {
		if l := p.Line(a.ID); l != nil {
			l.describe(a)
		}
	}
	if slots != nil {
		if used, _, e := slots.GetUpstreamPoolLoad(ctx, p.ID, ids[0]); e == nil {
			p.InUse = &used
		}
		if loads, e := slots.GetAccountConcurrencyBatch(ctx, ids); e == nil {
			for i := range p.Lines {
				l := &p.Lines[i]
				l.InUse = loads[l.AccountID]
			}
		}
	}
	return nil
}
func (l *UpstreamLine) describe(a *Account) {
	l.Name, l.Platform, l.Concurrency = a.Name, a.Platform, a.Concurrency
	l.GroupIDs = append([]int64{}, a.GroupIDs...)
	r := l.Rule
	if r == nil {
		r = poolDefaultRule()
	}
	l.CanProbe = a.Platform == PlatformOpenAI && a.Type == AccountTypeAPIKey && openai_compat.ShouldUseResponsesAPI(openAIAccountForModelProtocol(a, r.Model).Extra) && a.IsModelSupported(r.Model)
	_, err := modelTraceEnvironmentForAccount(a, r.TraceModel)
	l.CanTrace = err == nil && a.IsModelSupported(r.TraceModel)
}
func (l *UpstreamLine) quote() map[string]any {
	// An empty quote explicitly prevents a fallback to an unrelated or old reading.
	quote := map[string]any{}
	if l.SyncStatus == "ok" && l.ObservedRate != nil && *l.ObservedRate > 0 && l.RateAt != nil && l.RateSource != "" && l.RateSource != "sub2api_peak" {
		quote["source"], quote["rate"], quote["at"] = l.RateSource, *l.ObservedRate, l.RateAt.Unix()
	}
	return quote
}
func (l *UpstreamLine) fields(p *UpstreamPool, a *Account) map[string]any {
	m := map[string]any{"upstream_pool_id": p.ID, "upstream_pool_concurrency": p.Concurrency, "upstream_cost_first": p.CostFirst, "upstream_model_costs": l.ModelCosts,
		UpstreamBillingGroupSyncEnabledExtraKey: false}
	if p.Scheduling != nil {
		m["upstream_pool_scheduling"] = *p.Scheduling
	}
	if len(l.ModelRoutes) > 0 {
		m["upstream_model_routes"] = l.routeFields()
	}
	if p.UseGroupRate {
		m["upstream_pool_quote"] = l.quote()
	}
	if r := l.Rule; r != nil && l.Health.Isolated {
		groups := map[string]any{}
		for _, g := range r.GroupIDs {
			groups[strconv.FormatInt(g, 10)] = true
		}
		m["upstream_capability_hold"] = map[string]any{"model": a.GetMappedModel(r.Model), "mode": r.Mode, "groups": groups, "target_effort": poolTargetEffort(r)}
	}
	return m
}
func supportedPoolLine(a *Account, p *UpstreamPool) bool {
	return a != nil && (a.IsGateway() && a.GetCredential(GatewayUpstreamKindCredentialKey) == p.Kind || a.Type == AccountTypeAPIKey && (a.Platform == PlatformOpenAI || a.Platform == PlatformAnthropic)) && strings.TrimRight(a.GetCredential("base_url"), "/") == p.BaseURL && a.GetCredential("api_key") != ""
}

func inheritPoolState(l *UpstreamLine, old *UpstreamLine) error {
	l.InUse = 0
	l.RemoteID = ""
	l.RemoteDescription = ""
	l.SyncStatus = ""
	l.SyncHistory = nil
	l.ObservedRate = nil
	l.RateAt, l.RateSource, l.DefaultGroup = nil, "", false
	l.ObservedModels = nil
	l.ObservedGroups = nil
	l.Health = PoolHealth{}
	if old == nil {
		return nil
	}
	l.ObservedGroups = old.ObservedGroups
	l.RateAt, l.RateSource, l.DefaultGroup = old.RateAt, old.RateSource, old.DefaultGroup
	l.RemoteID, l.RemoteDescription, l.SyncStatus, l.SyncHistory, l.ObservedRate, l.ObservedModels, l.Health, l.ProviderKeyID = old.RemoteID, old.RemoteDescription, old.SyncStatus, old.SyncHistory, old.ObservedRate, old.ObservedModels, old.Health, old.ProviderKeyID
	if old.RemoteID != "" || old.SyncStatus == "ok" {
		l.RemoteGroup = old.RemoteGroup
	}
	if old.Rule == nil || l.Rule == nil || old.Rule.Mode != l.Rule.Mode || old.Rule.Model != l.Rule.Model || poolControlEffort(old.Rule) != poolControlEffort(l.Rule) || poolTargetEffort(old.Rule) != poolTargetEffort(l.Rule) || !slices.Equal(old.Rule.GroupIDs, l.Rule.GroupIDs) {
		if old.Health.Isolated {
			return poolInvalid("请先解除现有隔离再更换检测范围")
		}
		l.Health.Failures, l.Health.Passes = 0, 0
		l.Health.NextAt, l.Health.CheckedAt = nil, nil
		l.Health.Status, l.Health.Detail = "", ""
		l.Health.History = nil
	} else if old.Rule.Enabled != l.Rule.Enabled || old.Rule.Failures != l.Rule.Failures || old.Rule.Passes != l.Rule.Passes {
		l.Health.Failures, l.Health.Passes = 0, 0
	}
	if old.Rule != nil && l.Rule != nil && old.Rule.TraceModel != l.Rule.TraceModel {
		l.Health.Trace = ""
		l.Health.NextTrace = nil
	}
	return nil
}
func (s *UpstreamBillingProbeService) SavePool(ctx context.Context, p *UpstreamPool, admin AdminService, slots *ConcurrencyService) error {
	if err := p.Validate(); err != nil {
		return err
	}
	var before UpstreamPool
	if p.ID != 0 {
		old, err := s.Pool(ctx, p.ID)
		if err != nil {
			return err
		}
		before = *old
		if p.Revision != old.Revision || p.Kind != old.Kind || p.BaseURL != old.BaseURL || p.ProviderID != old.ProviderID {
			return ErrUpstreamPoolConflict
		}
	}
	p.InUse = nil
	p.LastSync = before.LastSync
	changing := []int64{}
	for _, l := range before.Lines {
		if p.Line(l.AccountID) == nil {
			changing = append(changing, l.AccountID)
		}
	}
	for i := range p.Lines {
		l := &p.Lines[i]
		old := before.Line(l.AccountID)
		if err := inheritPoolState(l, old); err != nil {
			return err
		}
		if l.AccountID > 0 && old == nil {
			changing = append(changing, l.AccountID)
			l.ProviderKeyID = ""
		}
	}
	return s.writePool(ctx, p, func(c context.Context, repo poolRepo) error {
		if p.hasNewLines() {
			tx := dbent.TxFromContext(c).Client()
			// Serialize concurrent imports to this site, even across different pools.
			if _, err := tx.ExecContext(c, "SELECT pg_advisory_xact_lock(hashtextextended($1, 937381))", p.BaseURL); err != nil {
				return err
			}
			local, err := poolLocalKeys(c, tx, p.BaseURL)
			if err != nil {
				return err
			}
			for _, l := range p.Lines {
				if l.AccountID == 0 && existingPoolKey(local, l.Secret) > 0 {
					return poolInvalid("此地址下已有相同 Key，请使用预览中的账号 ID 关联已有账号")
				}
			}
		}
		// Pair this lock with the admission reader's FOR SHARE. Once acquired,
		// no request can enter under the old binding after the occupancy check.
		locked := slices.Clone(changing)
		for _, l := range before.Lines {
			locked = append(locked, l.AccountID)
		}
		slices.Sort(locked)
		absent := map[int64]bool{}
		for _, id := range slices.Compact(locked) {
			rows, e := dbent.TxFromContext(c).Client().QueryContext(c, "SELECT deleted_at IS NULL FROM accounts WHERE id=$1 FOR UPDATE", id)
			if e != nil {
				return e
			}
			var live bool
			if rows.Next() {
				e = rows.Scan(&live)
			} else {
				absent[id] = true
				e = rows.Err()
			}
			e = errors.Join(e, rows.Close())
			if e != nil {
				return e
			}
			if old := before.Line(id); live && old != nil && old.Health.Isolated && p.Line(id) == nil {
				return poolInvalid("请先解除隔离再解绑")
			}
		}
		if len(changing) > 0 {
			if slots == nil || slots.cache == nil {
				return ErrUpstreamPoolConflict
			}
			loads, err := slots.GetAccountConcurrencyBatch(c, changing)
			if err != nil {
				return err
			}
			for _, id := range changing {
				if n, ok := loads[id]; !ok || n > 0 {
					return poolInvalid("绑定或解绑前请等待线路请求结束")
				}
				if before.Line(id) != nil {
					_, inUse, err := slots.GetUpstreamPoolLoad(c, p.ID, id)
					if err != nil {
						return err
					}
					if inUse != 0 {
						return poolInvalid("共享池仍有在途请求")
					}
				}
			}
		}
		for _, l := range before.Lines {
			if p.Line(l.AccountID) != nil || absent[l.AccountID] {
				continue
			}
			if e := repo.SetUpstreamPoolFields(c, l.AccountID, p.ID, map[string]any{}); e != nil {
				return e
			}
		}
		keys := map[string]bool{}
		for i := range p.Lines {
			l := &p.Lines[i]
			var a *Account
			var err error
			if l.AccountID == 0 {
				key := strings.TrimSpace(l.Secret)
				if key == "" || len(key) > 4096 || strings.ContainsAny(key, "\r\n") {
					return poolInvalid("请填写有效的 API Key")
				}
				cred := map[string]any{"api_key": key, "base_url": p.BaseURL}
				if len(l.InitialModels) > 0 {
					allow := make(map[string]any, len(l.InitialModels))
					for _, model := range l.InitialModels {
						allow[model] = model
					}
					cred["model_mapping"] = allow
				}
				kind := AccountTypeAPIKey
				if l.Platform == PlatformGateway {
					kind = AccountTypeGateway
					cred[GatewayUpstreamKindCredentialKey] = p.Kind
				}
				extra := map[string]any{}
				if l.Provenance != nil {
					extra["provider_binding"] = l.Provenance
					l.RemoteID, _ = l.Provenance["group_id"].(string)
					l.RemoteGroup, _ = l.Provenance["group_name"].(string)
				}
				a, err = admin.CreateAccount(c, &CreateAccountInput{Name: l.Name, Platform: l.Platform, Type: kind, Credentials: cred, Extra: extra, GroupIDs: l.GroupIDs, Priority: 50, Concurrency: l.Concurrency, SkipDefaultGroupBind: true})
				if err != nil {
					return err
				}
				l.AccountID = a.ID
				l.Secret = ""
			} else {
				a, err = s.accountRepo.GetByID(c, l.AccountID)
				if err != nil {
					return err
				}
			}
			if !supportedPoolLine(a, p) {
				return poolInvalid("仅可关联相同地址的 OpenAI、Anthropic API Key 或对应网关账号")
			}
			if a.Concurrency <= 0 {
				return poolInvalid("请先为已有账号配置正数并发上限，再关联共享池")
			}
			key := a.GetCredential("api_key")
			if keys[key] {
				return poolInvalid("不能重复导入同一个 Key")
			}
			keys[key] = true
			if len(l.ModelRoutes) > 0 && (a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey) {
				return poolInvalid("逐模型上游接口和采购价只适用于 OpenAI 原生 API Key")
			}
			// Validate the edited protocol, not the previous scheduler snapshot.
			draft := *a
			draft.Extra = make(map[string]any, len(a.Extra)+2)
			for k, v := range a.Extra {
				draft.Extra[k] = v
			}
			draft.Extra["upstream_pool_id"] = p.ID
			draft.Extra["upstream_model_routes"] = l.routeFields()
			l.describe(&draft)
			if r := l.Rule; r != nil {
				if r.Mode == "persistent" && (poolTargetEffort(r) != "disabled" || openai.GPT63ModelID(draft.GetMappedModel(r.Model)) != "gpt-6.3-astra") {
					return poolInvalid("目标档位隔离目前仅支持 Astra Persistent；其他组合请选择观察或模型隔离")
				}
				if r.Enabled && !l.CanProbe {
					return poolInvalid("模式对照需要支持 Responses 的 OpenAI API Key 及所选模型")
				}
				if r.TraceEnabled && !l.CanTrace {
					return poolInvalid("该账号或所选模型不支持指纹检测")
				}
				for _, g := range r.GroupIDs {
					if !slices.Contains(a.GroupIDs, g) {
						return poolInvalid("检测范围必须属于该线路的本站分组")
					}
				}
			}
			if err = repo.SetUpstreamPoolFields(c, a.ID, p.ID, l.fields(p, a)); err != nil {
				return err
			}
		}
		return nil
	})
}

// The revision is claimed before mutating child accounts. No remote calls
// are performed while the pool row is locked.
func (s *UpstreamBillingProbeService) writePool(ctx context.Context, p *UpstreamPool, fn func(context.Context, poolRepo) error) error {
	repo, ok := s.accountRepo.(poolRepo)
	if !ok {
		return errors.New("pool transaction unavailable")
	}
	originalID, originalRevision := p.ID, p.Revision
	err := repo.UpstreamPoolTransaction(ctx, func(c context.Context) error {
		tx := dbent.TxFromContext(c).Client()
		if p.ID == 0 {
			rows, err := tx.QueryContext(c, "INSERT INTO upstream_pools(name) VALUES($1) RETURNING id", p.Name)
			if err != nil {
				return ErrUpstreamPoolConflict
			}
			if !rows.Next() {
				return errors.Join(ErrUpstreamPoolConflict, rows.Err(), rows.Close())
			}
			err = errors.Join(rows.Scan(&p.ID), rows.Close())
			if err != nil {
				return err
			}
			p.Revision = 1
		} else {
			res, err := tx.ExecContext(c, "UPDATE upstream_pools SET revision=revision+1,name=$1,updated_at=NOW() WHERE id=$2 AND revision=$3", p.Name, p.ID, p.Revision)
			if err != nil {
				return ErrUpstreamPoolConflict
			}
			if n, e := res.RowsAffected(); e != nil || n != 1 {
				return ErrUpstreamPoolConflict
			}
			p.Revision++
		}
		if fn != nil {
			if err := fn(c, repo); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(c, "UPDATE upstream_pools SET config=$1::jsonb WHERE id=$2", string(raw), p.ID)
		return err
	})
	if err != nil {
		p.ID, p.Revision = originalID, originalRevision
	}
	return err
}
