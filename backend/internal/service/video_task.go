package service

import (
	"context"
	"time"
)

// VideoTask is an allowlisted panel read model, never an upstream response or
// APIKey object. Nullable facts remain unknown until supported by evidence.
// GenerationDurationMS requires trusted protocol generation-time evidence;
// neither FirstObservedTerminalAt nor video duration supplies that evidence.
type VideoTask struct {
	ID                       string            `json:"id"`
	TaskID                   string            `json:"-"`
	DisplayTaskID            string            `json:"task_id"`
	UserID                   int64             `json:"-"`
	AccountID                int64             `json:"-"`
	GroupID                  *int64            `json:"-"`
	Platform                 string            `json:"-"`
	APIKeyID                 int64             `json:"api_key_id"`
	APIKeyName               string            `json:"api_key_name"`
	Model                    string            `json:"model"`
	Protocol                 string            `json:"protocol"`
	Endpoint                 string            `json:"endpoint"`
	Status                   string            `json:"status"`
	PromptSummary            *string           `json:"prompt_summary"`
	RequestedResolution      *string           `json:"requested_resolution"`
	RequestedDurationSeconds *int              `json:"requested_duration_seconds"`
	CreatedAt                time.Time         `json:"created_at"`
	OutputCount              *int              `json:"output_count"`
	GenerationDurationMS     *int64            `json:"generation_duration_ms"`
	VideoDurationSeconds     *float64          `json:"video_duration_seconds"`
	ActualCost               *string           `json:"actual_cost"`
	SettlementStatus         string            `json:"settlement_status"`
	RefundStatus             string            `json:"refund_status"`
	Resolution               *string           `json:"resolution"`
	RefreshedAt              *time.Time        `json:"refreshed_at"`
	FirstObservedTerminalAt  *time.Time        `json:"-"`
	RefreshError             string            `json:"refresh_error"`
	PrechargedAmount         *string           `json:"precharged_amount,omitempty"`
	RefundAmount             *string           `json:"refund_amount,omitempty"`
	Outputs                  []VideoTaskOutput `json:"outputs"`
}

type VideoTaskKeyOption struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Time filters are inclusive after / exclusive before, expressed as instants.
// TaskID and Model use exact matches, not unbounded wildcard scans.
type VideoTaskFilter struct {
	UserID        int64
	APIKeyID      int64
	TaskID        string
	Model         string
	Status        string
	CreatedAfter  *time.Time
	CreatedBefore *time.Time
	Page          int
	PageSize      int
}

type VideoTaskRepository interface {
	Create(context.Context, *VideoTask) error
	List(context.Context, VideoTaskFilter) ([]VideoTask, int64, error)
	Get(context.Context, int64, string) (*VideoTask, error)
	BeginRefresh(context.Context, int64, string) (bool, error)
	SaveReceipt(context.Context, int64, string, *VideoTaskReceipt, string) error
	KeyOptions(context.Context, int64) ([]VideoTaskKeyOption, error)
}
