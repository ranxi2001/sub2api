package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

var ErrPelicanShowcaseItemNotFound = infraerrors.NotFound("PELICAN_SHOWCASE_ITEM_NOT_FOUND", "showcase item not found")

// PelicanShowcaseItem is one gallery snapshot. It deliberately carries no account
// identity: users only see the group, model, reasoning effort and timing.
type PelicanShowcaseItem struct {
	ID              int64     `json:"id"`
	GroupID         int64     `json:"group_id"`
	ModelID         string    `json:"model_id"`
	ReasoningEffort string    `json:"reasoning_effort"`
	LatencyMs       int64     `json:"latency_ms"`
	GeneratedAt     time.Time `json:"generated_at"`
	// ResponseText is the raw model output; only the single-item read fills it.
	ResponseText string `json:"response_text,omitempty"`
}

type PelicanShowcaseGroup struct {
	ID       int64                  `json:"id"`
	Name     string                 `json:"name"`
	Platform string                 `json:"platform"`
	Items    []*PelicanShowcaseItem `json:"items"`
}

// PelicanShowcaseView is the user gallery. RetentionDays is 0 when auto cleanup is off.
type PelicanShowcaseView struct {
	SelfTestEnabled bool                    `json:"self_test_enabled,omitempty"`
	Enabled         bool                    `json:"enabled"`
	APIEnabled      bool                    `json:"api_enabled"`
	MaxItems        int                     `json:"max_items"`
	RetentionDays   int                     `json:"retention_days"`
	Groups          []*PelicanShowcaseGroup `json:"groups"`
}

// PelicanShowcaseSnapshot is one group test output copied into the gallery.
type PelicanShowcaseSnapshot struct {
	QuestionConfig  *PelicanTestConfig
	MaxTokens       int
	GroupID         int64
	SourceResultID  int64
	ModelID         string
	ReasoningEffort string
	ResponseText    string
	LatencyMs       int64
	GeneratedAt     time.Time
}

// PelicanShowcaseRepository stores gallery snapshots. The gallery shows the groups that
// have a Pelican group test plan. A zero since/before time means "no age limit".
type PelicanShowcaseRepository interface {
	// Publish stores the snapshot, then trims its group to maxItems.
	Publish(ctx context.Context, snapshot PelicanShowcaseSnapshot, maxItems int) error
	// Prune deletes snapshots of groups without a plan, beyond maxItems per group, or generated before `before`.
	Prune(ctx context.Context, maxItems int, before time.Time) error
	// ListGroups returns the groups with a plan that still exist and are active, in display order.
	ListGroups(ctx context.Context) ([]*PelicanShowcaseGroup, error)
	// ListItems returns up to maxItems newest snapshots per group, without the HTML.
	ListItems(ctx context.Context, groupIDs []int64, maxItems int, since time.Time) ([]*PelicanShowcaseItem, error)
	// GetItem returns one snapshot with its HTML if it is still within the gallery limits; nil otherwise.
	GetItem(ctx context.Context, id int64, maxItems int, since time.Time) (*PelicanShowcaseItem, error)
	Delete(ctx context.Context, id int64) (bool, error)
}

type pelicanShowcaseSettings interface {
	GetPelicanShowcaseRuntime(ctx context.Context) (PelicanShowcaseRuntime, error)
	UpdatePelicanShowcaseSettings(ctx context.Context, enabled bool, cfg PelicanShowcaseConfig, apiEnabled *bool) (PelicanShowcaseRuntime, error)
}

// PelicanShowcaseService publishes Pelican group test HTML to the user gallery and
// enforces its limits. The gallery keeps copies, so admin history cleanup does not
// empty it; the gallery has its own count and age limits instead.
type PelicanShowcaseService struct {
	SelfTests *PelicanSelfTestService
	repo      PelicanShowcaseRepository
	settings  pelicanShowcaseSettings
}

func NewPelicanShowcaseService(repo PelicanShowcaseRepository, settingService *SettingService) *PelicanShowcaseService {
	return &PelicanShowcaseService{repo: repo, settings: settingService}
}

// PublishGroupResult copies a successful group test answer with real HTML/SVG into the
// group's gallery. It also publishes while the gallery is switched off, so a gallery
// opened later starts with recent answers. Errors are logged, never returned, so the admin
// history write is unaffected.
func (s *PelicanShowcaseService) PublishGroupResult(ctx context.Context, groupID int64, result *PelicanGroupTestResult) {
	if s == nil || result == nil || result.ID <= 0 || groupID <= 0 || result.Status != "success" {
		return
	}
	if pelicanCompleteArtworkError(result.ResponseText) != "" {
		return
	}
	runtime, err := s.settings.GetPelicanShowcaseRuntime(ctx)
	if err != nil {
		logger.LegacyPrintf("service.pelican_showcase", "publish result=%d skipped: %v", result.ID, err)
		return
	}
	snapshot := PelicanShowcaseSnapshot{
		GroupID:        groupID,
		SourceResultID: result.ID,
		QuestionConfig: result.PelicanConfig,
		MaxTokens:      result.maxTokens,
		ResponseText:   result.ResponseText,
		LatencyMs:      result.LatencyMs,
		GeneratedAt:    result.StartedAt,
	}
	if cfg := result.PelicanConfig; cfg != nil {
		snapshot.ModelID, snapshot.ReasoningEffort = cfg.ModelID, cfg.ReasoningEffort
	}
	if snapshot.GeneratedAt.IsZero() {
		snapshot.GeneratedAt = result.CreatedAt
	}
	if err := s.repo.Publish(ctx, snapshot, runtime.Config.MaxItems); err != nil {
		logger.LegacyPrintf("service.pelican_showcase", "publish result=%d failed: %v", result.ID, err)
	}
}

// Settings returns the gallery switch and limits for the admin page.
func (s *PelicanShowcaseService) Settings(ctx context.Context) (PelicanShowcaseRuntime, error) {
	return s.settings.GetPelicanShowcaseRuntime(ctx)
}

// UpdateSettings saves the gallery switch and limits from the admin page.
func (s *PelicanShowcaseService) UpdateSettings(ctx context.Context, enabled bool, cfg PelicanShowcaseConfig, apiEnabled *bool) (PelicanShowcaseRuntime, error) {
	return s.settings.UpdatePelicanShowcaseSettings(ctx, enabled, cfg, apiEnabled)
}

// Cleanup enforces the gallery limits: groups whose plans were deleted, snapshots
// beyond the per-group count and, with auto cleanup on, snapshots past the retention
// window. It also runs while the gallery is switched off, like paused-plan history
// cleanup. Unreadable settings skip the round, so a bad config never deletes snapshots.
func (s *PelicanShowcaseService) Cleanup(ctx context.Context, now time.Time) {
	if s == nil {
		return
	}
	runtime, err := s.settings.GetPelicanShowcaseRuntime(ctx)
	if err != nil {
		logger.LegacyPrintf("service.pelican_showcase", "cleanup skipped: %v", err)
		return
	}
	cfg := runtime.Config
	before := cfg.retentionCutoff(now)
	// User works share the age policy only. Their volume must never evict scheduled answers.
	if s.SelfTests != nil && !before.IsZero() {
		if err := s.SelfTests.repo.Cleanup(ctx, before); err != nil {
			logger.LegacyPrintf("service.pelican_self", "cleanup failed: %v", err)
		}
	}
	if err := s.repo.Prune(ctx, cfg.MaxItems, before); err != nil {
		logger.LegacyPrintf("service.pelican_showcase", "cleanup failed: %v", err)
	}
}

// View returns the gallery without HTML bodies: every group with a group test plan, in the
// groups' display order. Groups without snapshots are kept so users see which groups are
// showcased. Limits apply at read time as well, so a lowered limit or a deleted plan is
// hidden before the next cleanup round deletes its snapshots.
func (s *PelicanShowcaseService) View(ctx context.Context, now time.Time) (*PelicanShowcaseView, error) {
	runtime, err := s.settings.GetPelicanShowcaseRuntime(ctx)
	if err != nil {
		return nil, err
	}
	cfg := runtime.Config
	view := &PelicanShowcaseView{Enabled: runtime.Enabled, APIEnabled: runtime.Enabled && runtime.APIEnabled,
		MaxItems: cfg.MaxItems, Groups: []*PelicanShowcaseGroup{}}
	if cfg.AutoCleanup {
		view.RetentionDays = cfg.RetentionDays
	}
	if !runtime.Enabled {
		return view, nil
	}
	groups, err := s.repo.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return view, nil
	}
	groupIDs := make([]int64, 0, len(groups))
	byID := make(map[int64]*PelicanShowcaseGroup, len(groups))
	for _, group := range groups {
		group.Items = []*PelicanShowcaseItem{}
		groupIDs = append(groupIDs, group.ID)
		byID[group.ID] = group
	}
	items, err := s.repo.ListItems(ctx, groupIDs, cfg.MaxItems, cfg.retentionCutoff(now))
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if group := byID[item.GroupID]; group != nil {
			group.Items = append(group.Items, item)
		}
	}
	view.Groups = groups
	return view, nil
}

// Item returns one snapshot with its HTML, only while the gallery would still show it.
func (s *PelicanShowcaseService) Item(ctx context.Context, id int64, now time.Time) (*PelicanShowcaseItem, error) {
	runtime, err := s.settings.GetPelicanShowcaseRuntime(ctx)
	if err != nil {
		return nil, err
	}
	cfg := runtime.Config
	if !runtime.Enabled || id <= 0 {
		return nil, ErrPelicanShowcaseItemNotFound
	}
	item, err := s.repo.GetItem(ctx, id, cfg.MaxItems, cfg.retentionCutoff(now))
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, ErrPelicanShowcaseItemNotFound
	}
	return item, nil
}

// Remove deletes one snapshot, letting admins take an unwanted result off the gallery.
func (s *PelicanShowcaseService) Remove(ctx context.Context, id int64) error {
	deleted, err := s.repo.Delete(ctx, id)
	if err != nil {
		return err
	}
	if !deleted {
		return ErrPelicanShowcaseItemNotFound
	}
	return nil
}
