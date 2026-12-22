package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const (
	SettingKeyPelicanSelfTests = "pelican_self_tests"
	pelicanSelfMaxBatch        = 8
)

var (
	ErrPelicanSelfClosed = infraerrors.Forbidden("PELICAN_SELF_CLOSED", "Self tests are disabled")
	ErrPelicanSelfSource = infraerrors.BadRequest("PELICAN_SOURCE_UNAVAILABLE", "Original question unavailable")
	errPelicanParameters = infraerrors.BadRequest("PELICAN_PARAMETERS", "Unsupported model, effort or output limit")
	errPelicanAccess     = infraerrors.Forbidden("PELICAN_SELF_ACCESS", "The selected group is unavailable for self tests")
)

type PelicanSelfSettings struct {
	Enabled  bool      `json:"enabled"`
	GroupIDs []int64   `json:"group_ids"`
	Since    time.Time `json:"-"`
}

type PelicanSelfInput struct {
	BatchID        string  `json:"batch_id"`
	GroupID        int64   `json:"group_id"`
	Prompt         *string `json:"prompt,omitempty"`
	PersonalRandom bool    `json:"personal_random,omitempty"`
	Public         bool    `json:"public"`
	ModelID        string  `json:"model_id"`
	Effort         string  `json:"reasoning_effort"`
	Count          int     `json:"count"`
	SourceKind     string  `json:"source_kind"`
	SourceID       int64   `json:"source_id"`
	Confirmed      bool    `json:"confirmed"`
}

// Only the server constructs this snapshot, including for repeats of old bank revisions.
type PelicanSelfBatch struct {
	PelicanSelfInput
	UserID    int64
	KeyID     int64
	Personal  bool
	Question  *PelicanTestConfig
	Name      string
	MaxTokens int
}

type PelicanSelfSample struct {
	ID        int64
	RequestID string
}

type PelicanSelfQuery struct {
	UserID                 int64
	Admin                  bool
	ID                     int64
	Grouped                bool
	GroupID                int64
	Group, Model, Question string
	Offset, Limit          int
}

// The anonymous list and detail never select billing, identity or diagnostic fields.
type PelicanSelfWork struct {
	PelicanShowcaseItem
	Platform   string              `json:"platform,omitempty"`
	GroupCount int                 `json:"group_count,omitempty"`
	GroupName  string              `json:"group_name"`
	Question   string              `json:"question"`
	Private    *PelicanSelfDetails `json:"private,omitempty"`
}

type PelicanSelfDetails struct {
	Personal   bool     `json:"personal,omitempty"`
	Status     string   `json:"status"`
	SourceKind string   `json:"source_kind,omitempty"`
	SourceID   int64    `json:"source_id,omitempty"`
	Error      string   `json:"error,omitempty"`
	Cost       *float64 `json:"cost"`
	Removed    bool     `json:"removed"`
	UserID     int64    `json:"user_id,omitempty"`
	RequestID  string   `json:"request_id,omitempty"`
}

type PelicanSelfTestRepository interface {
	PersonalBank(context.Context, int64) (*PelicanPersonalBank, error)
	SavePersonalBank(context.Context, int64, *PelicanPersonalBank) error
	Reserve(context.Context, PelicanSelfBatch) ([]PelicanSelfSample, bool, error)
	Finish(context.Context, int64, string, string, int64) error
	List(context.Context, PelicanSelfSettings, PelicanSelfQuery) ([]PelicanSelfWork, error)
	Source(context.Context, PelicanSelfSettings, string, int64, int64) (*PelicanTestConfig, int, error)
	Remove(context.Context, int64) error
	SetVisibility(context.Context, PelicanSelfSettings, int64, int64, bool) error
	Cleanup(context.Context, time.Time) error
}

type PelicanSelfTestService struct {
	repo     PelicanSelfTestRepository
	settings *SettingService
	gallery  *PelicanShowcaseService
	keys     *APIKeyService
	gateway  *GatewayService
	billing  *BillingService
}

func ProvidePelicanShowcaseService(repo PelicanShowcaseRepository, settings *SettingService, samples PelicanSelfTestRepository, keys *APIKeyService, gateway *GatewayService, billing *BillingService) *PelicanShowcaseService {
	gallery := NewPelicanShowcaseService(repo, settings)
	gallery.SelfTests = &PelicanSelfTestService{samples, settings, gallery, keys, gateway, billing}
	return gallery
}

func (cfg PelicanSelfSettings) valid() bool {
	return (!cfg.Enabled || len(cfg.GroupIDs) > 0) &&
		!slices.ContainsFunc(cfg.GroupIDs, func(id int64) bool { return id <= 0 })
}

func (s *PelicanSelfTestService) Settings(ctx context.Context) (PelicanSelfSettings, error) {
	cfg := PelicanSelfSettings{GroupIDs: []int64{}}
	vals, err := s.settings.settingRepo.GetMultiple(ctx, []string{SettingKeyPelicanSelfTests})
	if err != nil {
		return cfg, err
	}
	if raw := vals[SettingKeyPelicanSelfTests]; raw != "" {
		if err = json.Unmarshal([]byte(raw), &cfg); err != nil || !cfg.valid() {
			return PelicanSelfSettings{}, errors.New("invalid pelican self-test settings")
		}
	}
	return cfg, nil
}

func (s *PelicanSelfTestService) Update(ctx context.Context, cfg PelicanSelfSettings) error {
	if !cfg.valid() {
		return infraerrors.BadRequest("PELICAN_SELF_CONFIG", "Invalid group selection")
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.settings.settingRepo.Set(ctx, SettingKeyPelicanSelfTests, string(raw))
}

func (s *PelicanSelfTestService) runtime(ctx context.Context, admin bool) (PelicanSelfSettings, error) {
	cfg, err := s.Settings(ctx)
	if err != nil {
		return cfg, err
	}
	gallery, err := s.gallery.Settings(ctx)
	if err != nil {
		return cfg, err
	}
	if !admin && (!gallery.Enabled || !cfg.Enabled) {
		return cfg, ErrPelicanSelfClosed
	}
	cfg.Since = gallery.Config.retentionCutoff(time.Now())
	return cfg, nil
}

type pelicanGroupChoice struct {
	ID     int64               `json:"id"`
	Name   string              `json:"name"`
	Models map[string][]string `json:"models"`
}
type PelicanSelfOptions struct {
	Groups   []pelicanGroupChoice `json:"groups"`
	MaxCount int                  `json:"max_count"`
}

func (s *PelicanSelfTestService) groups(ctx context.Context, uid int64, cfg PelicanSelfSettings) ([]Group, error) {
	groups, err := s.keys.GetAvailableGroups(ctx, uid)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(groups, func(g Group) bool {
		return !slices.Contains(cfg.GroupIDs, g.ID) || g.CodexCLIOnly || (!isOpenAIResponsesGatewayPlatform(g.Platform) && g.Platform != PlatformAnthropic)
	}), nil
}

// Use the gateway's model catalog, including per-group allowlists and effort ceilings.
// Never silently lower the effort on a comparison.
func (s *PelicanSelfTestService) models(ctx context.Context, g *Group) map[string][]string {
	ids := s.gateway.GetAvailableModels(ctx, &g.ID, g.Platform)
	// Only fall back to platform defaults for groups with an upstream.
	if ids == nil && g.AccountCount == 0 {
		return nil
	}
	ids = ModelListingSource(g.Platform, ids, DefaultModelIDsForPlatform(g.Platform))
	if g.ModelAllowlistEnabled() {
		ids = g.ModelAllowlist.FilterForListing(ids)
	}
	out := map[string][]string{}
	if g.Platform == PlatformAnthropic {
		for _, id := range ids {
			if levels := claude.EffortLevelsForModel(id); len(levels) > 0 {
				out[id] = levels
			}
		}
		return out
	}
	raw, err := s.gateway.BuildCodexModelsManifestForGroup(ctx, g, "", ids)
	if err != nil {
		return out
	}
	for _, model := range gjson.GetBytes(raw, "models").Array() {
		id := model.Get("slug").String()
		if id == "" || IsGPTImageGenerationModel(id) || !slices.Contains(ids, id) {
			continue
		}
		for _, level := range model.Get("supported_reasoning_levels").Array() {
			effort := normalizePelicanReasoningEffort(level.Get("effort").String())
			if effort == "" {
				continue
			}
			payload := []byte(`{"reasoning":{"effort":"` + effort + `"}}`)
			_, changed, policyErr := ApplyReasoningEffortPolicy(payload, g.MaxReasoningEffort, g.ReasoningEffortMappings, g.MaxReasoningEffortOverLimit, id)
			if policyErr == nil && !changed {
				out[id] = append(out[id], effort)
			}
		}
	}
	return out
}

func (s *PelicanSelfTestService) Options(ctx context.Context, uid int64) (*PelicanSelfOptions, error) {
	cfg, err := s.runtime(ctx, false)
	if err != nil {
		return nil, err
	}
	groups, err := s.groups(ctx, uid, cfg)
	if err != nil {
		return nil, err
	}
	denied, err := s.keys.GetUserGroupDeniedModels(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := &PelicanSelfOptions{Groups: []pelicanGroupChoice{}, MaxCount: pelicanSelfMaxBatch}
	for i := range groups {
		g := &groups[i]
		choice := pelicanGroupChoice{ID: g.ID, Name: g.Name, Models: s.models(ctx, g)}
		if rules := denied[g.ID]; len(rules) > 0 {
			maps.DeleteFunc(choice.Models, func(id string, _ []string) bool { return UserGroupDeniesModel(rules, id) })
		}
		if len(choice.Models) > 0 {
			out.Groups = append(out.Groups, choice)
		}
	}
	return out, nil
}

func (s *PelicanSelfTestService) List(ctx context.Context, q PelicanSelfQuery) ([]PelicanSelfWork, error) {
	cfg, err := s.runtime(ctx, q.Admin)
	if err != nil {
		return nil, err
	}
	return s.repo.List(ctx, cfg, q)
}

func (s *PelicanSelfTestService) Remove(ctx context.Context, id int64) error {
	return s.repo.Remove(ctx, id)
}

func (s *PelicanSelfTestService) SetVisibility(ctx context.Context, uid, id int64, public bool) error {
	cfg, err := s.runtime(ctx, false)
	if err != nil {
		return err
	}
	return s.repo.SetVisibility(ctx, cfg, uid, id, public)
}

func pelicanQuestionName(cfg *PelicanTestConfig) string {
	// Only show a short title, never the full station plan or stored instructions.
	if cfg.PelicanQuestion == nil {
		return "—"
	}
	title := strings.TrimSpace(cfg.PelicanQuestion.Prompt)
	if _, after, ok := strings.Cut(title, "2D 动画。"); ok {
		title = after
	}
	if before, _, ok := strings.Cut(title, "："); ok {
		title = before
	}
	runes := []rune(title)
	return string(runes[:min(len(runes), 48)])
}

type PelicanSelfQuote struct {
	Estimated *float64 `json:"estimated"`
	MaxTokens int      `json:"max_tokens"`
	Question  string   `json:"question,omitempty"`
}

func (s *PelicanSelfTestService) prepare(ctx context.Context, uid int64, in PelicanSelfInput) (*Group, *PelicanSelfBatch, error) {
	cfg, err := s.runtime(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	if in.Count < 1 || in.Count > pelicanSelfMaxBatch || len(in.ModelID) > 100 || in.ModelID == "" || in.GroupID <= 0 || in.Effort == "" {
		return nil, nil, errPelicanParameters
	}
	groups, err := s.groups(ctx, uid, cfg)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(groups, func(g Group) bool { return g.ID == in.GroupID })
	if i < 0 {
		return nil, nil, errPelicanAccess
	}
	g := &groups[i]
	user, err := s.keys.userRepo.GetByID(ctx, uid)
	if err != nil {
		return nil, nil, err
	}
	if user == nil || !user.IsActive() {
		return nil, nil, errPelicanAccess
	}
	if !g.IsSubscriptionType() && user.Balance <= 0 {
		return nil, nil, infraerrors.Forbidden("PELICAN_BALANCE", "Insufficient balance")
	}
	if !slices.Contains(s.models(ctx, g)[in.ModelID], in.Effort) {
		return nil, nil, errPelicanParameters
	}
	if s.keys.userGroupRateRepo != nil {
		denied, err := s.keys.userGroupRateRepo.GetDeniedModelsByUserAndGroup(ctx, uid, g.ID)
		if err != nil {
			return nil, nil, err
		}
		if UserGroupDeniesModel(denied, in.ModelID) {
			return nil, nil, errPelicanAccess
		}
	}
	batch := &PelicanSelfBatch{UserID: uid, PelicanSelfInput: in, Personal: !in.Public}
	if g.Platform == PlatformAnthropic {
		batch.MaxTokens = pelicanClaudeMaxTokens
	}
	if in.Prompt != nil || in.PersonalRandom {
		if in.SourceID != 0 || in.SourceKind != "" || (in.Prompt != nil && in.PersonalRandom) {
			return nil, nil, errPelicanParameters
		}
		batch.Question, err = s.personalQuestion(ctx, uid, in.Prompt)
		if err != nil {
			return nil, nil, err
		}
		return g, batch, nil
	}
	if in.SourceID == 0 && in.SourceKind == "" {
		return g, batch, nil
	}
	if in.SourceID <= 0 || (in.SourceKind != "station" && in.SourceKind != "user" && in.SourceKind != "mine") {
		return nil, nil, ErrPelicanSelfSource
	}
	if in.SourceKind == "station" {
		if _, err = s.gallery.Item(ctx, in.SourceID, time.Now()); err != nil {
			return nil, nil, ErrPelicanSelfSource
		}
	}
	question, limit, err := s.repo.Source(ctx, cfg, in.SourceKind, in.SourceID, uid)
	if err != nil {
		return nil, nil, err
	}
	if question == nil || strings.TrimSpace(question.ActualPrompt) == "" || question.Quality != nil || (question.QuestionKind != "" && question.QuestionKind != "pelican") {
		return nil, nil, ErrPelicanSelfSource
	}
	if question.ReasoningEffort != in.Effort || batch.MaxTokens != limit {
		return nil, nil, errPelicanParameters
	}
	batch.Question = question
	batch.Name = pelicanQuestionName(question)
	return g, batch, nil
}

func (s *PelicanSelfTestService) Quote(ctx context.Context, uid int64, in PelicanSelfInput) (*PelicanSelfQuote, error) {
	g, b, err := s.prepare(ctx, uid, in)
	if err != nil {
		return nil, err
	}
	out := &PelicanSelfQuote{MaxTokens: b.MaxTokens, Question: b.Name}
	rates, err := s.keys.GetUserGroupRates(ctx, uid)
	if err != nil {
		return out, nil
	}
	factor, ok := rates[in.GroupID]
	if !ok {
		factor = g.RateMultiplier
	}
	// A transparent reference scenario; no reservation or billing on this path.
	cost, err := s.billing.CalculateCostUnified(CostInput{Ctx: ctx, Model: in.ModelID, GroupID: &g.ID, Group: g,
		RateMultiplier: factor * g.PeakMultiplierAt(time.Now()), ReasoningEffort: in.Effort, Resolver: s.gateway.resolver,
		RequestCount: 1, Tokens: UsageTokens{InputTokens: 500, OutputTokens: 4000}})
	if err == nil && cost != nil {
		amount := cost.ActualCost * float64(in.Count)
		out.Estimated = &amount
	}
	return out, nil
}

func (s *PelicanSelfTestService) Start(ctx context.Context, uid int64, in PelicanSelfInput, router http.Handler, clientIP string) ([]int64, error) {
	if _, err := uuid.Parse(in.BatchID); err != nil || len(in.BatchID) != 36 || !in.Confirmed || router == nil {
		return nil, errPelicanParameters
	}
	g, b, err := s.prepare(ctx, uid, in)
	if err != nil {
		return nil, err
	}
	if b.Question == nil {
		// Quotes may omit a question. Starting a paid test requires an explicit source.
		return nil, errPelicanParameters
	}
	b.Name = pelicanQuestionName(b.Question)
	b.Question.ReasoningEffort = in.Effort
	b.Question.ModelID = in.ModelID
	key, err := s.keys.pelicanBillingKey(ctx, uid, g)
	if err != nil {
		return nil, err
	}
	b.KeyID = key.ID
	samples, fresh, err := s.repo.Reserve(ctx, *b)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(samples))
	for i, sample := range samples {
		ids[i] = sample.ID
		if fresh {
			// A detached context lets navigation cancel the panel request without retrying a paid call.
			go s.run(router, clientIP, key, b, sample)
		}
	}
	return ids, nil
}

type PelicanPersonalBank struct {
	Revision  int64    `json:"revision"`
	Questions []string `json:"questions"`
}

func (s *PelicanSelfTestService) PersonalBank(ctx context.Context, uid int64, edit *PelicanPersonalBank) (*PelicanPersonalBank, error) {
	if _, err := s.runtime(ctx, false); err != nil {
		return nil, err
	}
	if edit == nil {
		return s.repo.PersonalBank(ctx, uid)
	}
	if edit.Questions == nil || len(edit.Questions) > 100 || edit.Revision < 0 {
		return nil, infraerrors.BadRequest("INVALID_PELICAN_BANK", "Expected up to 100 questions")
	}
	seen := make(map[string]bool, len(edit.Questions))
	for i, raw := range edit.Questions {
		p := strings.TrimSpace(raw)
		if !validPelicanPrompt(p) {
			return nil, infraerrors.BadRequest("INVALID_PELICAN_PROMPT", "Invalid HTML drawing prompt")
		}
		if seen[p] {
			return nil, infraerrors.BadRequest("DUPLICATE_PELICAN_PROMPT", "Duplicate question")
		}
		seen[p] = true
		edit.Questions[i] = p
	}
	if err := s.repo.SavePersonalBank(ctx, uid, edit); err != nil {
		return nil, err
	}
	return edit, nil
}

func (s *PelicanSelfTestService) personalQuestion(ctx context.Context, uid int64, prompt *string) (*PelicanTestConfig, error) {
	var p string
	if prompt != nil {
		p = strings.TrimSpace(*prompt)
	} else {
		bank, err := s.repo.PersonalBank(ctx, uid)
		if err != nil {
			return nil, err
		}
		if len(bank.Questions) == 0 {
			return nil, infraerrors.BadRequest("PELICAN_EMPTY_BANK", "The personal bank is empty")
		}
		p = bank.Questions[pelicanQuestionIndex("personal", uuid.NewString(), len(bank.Questions))]
	}
	if !validPelicanPrompt(p) {
		return nil, infraerrors.BadRequest("INVALID_PELICAN_PROMPT", "Invalid HTML drawing prompt")
	}
	q := &PelicanTestConfig{QuestionKind: "pelican", Prompt: p, PelicanQuestion: &PelicanQuestion{Source: "personal", Prompt: p}}
	q.ActualPrompt = intelligenceTestPrompt(q)
	return q, nil
}
