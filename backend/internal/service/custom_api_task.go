package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// CustomAPITask is one accepted task of a custom interface. The customer pays
// when it succeeds, whether or not the customer ever asks for the result.
type CustomAPITask struct {
	ID            int64             `json:"id"`
	API           string            `json:"api"`
	TaskID        string            `json:"task_id"`
	UserID        int64             `json:"user_id"`
	APIKeyID      int64             `json:"api_key_id"`
	GroupID       *int64            `json:"group_id,omitempty"`
	AccountID     int64             `json:"account_id"`
	Model         string            `json:"model"`
	UpstreamModel string            `json:"upstream_model"`
	State         string            `json:"state"`
	Error         string            `json:"error,omitempty"`
	Checks        int               `json:"checks"`
	CreatedAt     time.Time         `json:"created_at"`
	FinishedAt    *time.Time        `json:"finished_at,omitempty"`
	Data          CustomAPITaskData `json:"-"`
	// Shown to administrators.
	Meter  CustomAPIMeter `json:"meter"`
	Result string         `json:"result,omitempty"`
	User   string         `json:"user,omitempty"`
}

// CustomAPITaskData is what settlement needs of the request that created the
// task. It has no prompt and no key.
type CustomAPITaskData struct {
	HoldID         string                `json:"hold_id,omitempty"`
	Parts          map[string]string     `json:"parts,omitempty"`
	Meter          CustomAPIMeter        `json:"meter"`
	UsageSnapshot  *CustomAPIUsage       `json:"usage_snapshot,omitempty"`
	Result         string                `json:"result,omitempty"`
	OriginalModel  string                `json:"original_model,omitempty"`
	Endpoint       string                `json:"endpoint,omitempty"`
	Upstream       string                `json:"upstream,omitempty"`
	UserAgent      string                `json:"user_agent,omitempty"`
	IP             string                `json:"ip,omitempty"`
	SessionID      string                `json:"session_id,omitempty"`
	SubscriptionID int64                 `json:"subscription_id,omitempty"`
	Request        *PricingRequest       `json:"request,omitempty"`
	Pricing        json.RawMessage       `json:"pricing,omitempty"`
	AgentPricing   *AgentBillingSnapshot `json:"agent_pricing,omitempty"`
	FundingLeaseID string                `json:"funding_lease_id,omitempty"`
	QuotaPlatform  string                `json:"quota_platform,omitempty"`
}

const (
	// A succeeded task waits for its charge. The others below are final.
	CustomTaskSettled  = "settled"
	CustomTaskUnpriced = "unmeasured" // Succeeded without the usage fields.
	CustomTaskExpired  = "expired"    // Never finished as far as we know.

	customAPIBillingPrefix = "custom-api:"
	customTaskMaxAge       = 72 * time.Hour
)

var ErrCustomAPITaskExists = errors.New("custom API task exists")

type CustomAPITaskRepository interface {
	Create(ctx context.Context, task *CustomAPITask, checkAt time.Time) error
	// Find only returns tasks that this API key created.
	Find(ctx context.Context, api, taskID string, apiKeyID int64) (*CustomAPITask, error)
	// Finish moves a running task on. False means that it was not running.
	Finish(ctx context.Context, id int64, state, message string, data CustomAPITaskData, retryAt time.Time) (bool, error)
	// Close ends a succeeded task after its charge.
	Close(ctx context.Context, id int64, state string) error
	// Due leases unfinished work, so that two nodes never take the same task.
	Due(ctx context.Context, lease time.Duration, limit int) ([]CustomAPITask, error)
	Postpone(ctx context.Context, id int64, checkAt time.Time, message string) error
	Recent(ctx context.Context, api string, limit int) ([]CustomAPITask, error)
	// Unfinished names an interface other than these that still has tasks to
	// check or to charge.
	Unfinished(ctx context.Context, except []string) (string, error)
	// Key loads the key that created a task, even if it was deleted since.
	Key(ctx context.Context, id int64) (key *APIKey, deleted bool, err error)
	// Accounts lists the accounts that offer any custom interface.
	Accounts(ctx context.Context) ([]CustomAPIAccount, error)
}

// BillingRequestID is the same however often a task is settled.
func (t *CustomAPITask) BillingRequestID() string {
	return customAPIBillingPrefix + t.API + ":" + strconv.FormatInt(t.ID, 10)
}

// nextCustomCheck asks often while an answer is likely and rarely later on.
func nextCustomCheck(created, now time.Time) time.Time {
	switch age := now.Sub(created); {
	case age < 10*time.Minute:
		return now.Add(30 * time.Second)
	case age < 2*time.Hour:
		return now.Add(2 * time.Minute)
	default:
		return now.Add(10 * time.Minute)
	}
}

func (s *CustomUpstreamService) CreateTask(ctx context.Context, task *CustomAPITask) error {
	// The customer usually asks first.
	return s.tasks.Create(ctx, task, time.Now().Add(time.Minute))
}

func (s *CustomUpstreamService) FindTask(ctx context.Context, api, taskID string, apiKeyID int64) (*CustomAPITask, error) {
	return s.tasks.Find(ctx, api, taskID, apiKeyID)
}

func (s *CustomUpstreamService) RecentTasks(ctx context.Context, api string) ([]CustomAPITask, error) {
	return s.tasks.Recent(ctx, api, 50)
}

func (s *CustomUpstreamService) DueTasks(ctx context.Context) ([]CustomAPITask, error) {
	return s.tasks.Due(ctx, 2*time.Minute, 16)
}

// ObserveTask takes in an answer about a task. True means that the task has
// just succeeded and has to be charged now.
func (s *CustomUpstreamService) ObserveTask(ctx context.Context, api *CustomAPIRoute, task *CustomAPITask, answer []byte) (bool, error) {
	if task.State != CustomTaskRunning {
		return false, nil
	}
	reading := api.Read(answer)
	if reading.State == CustomTaskRunning {
		return false, nil
	}
	data := task.Data
	data.Result = reading.Result
	state, message := CustomTaskFailed, firstNonEmpty(reading.Error, reading.Status)
	if reading.State == CustomTaskSucceeded {
		state, message = CustomTaskSucceeded, ""
		if data.Meter = api.MeasureSnapshot(data.UsageSnapshot, data.Meter, answer); !data.Meter.Measured() {
			state, message = CustomTaskUnpriced, "The answer has no usage at the configured fields."
		}
	}
	changed, err := s.tasks.Finish(ctx, task.ID, state, message, data, time.Now().Add(time.Minute))
	if err != nil || !changed {
		return false, err
	}
	task.State, task.Data = state, data
	return state == CustomTaskSucceeded, nil
}

// KeepWaiting plans the next check of a task that has not finished.
func (s *CustomUpstreamService) KeepWaiting(ctx context.Context, task *CustomAPITask, message string) error {
	now := time.Now()
	if task.State == CustomTaskRunning && now.Sub(task.CreatedAt) > customTaskMaxAge {
		_, err := s.tasks.Finish(ctx, task.ID, CustomTaskExpired, message, task.Data, now)
		return err
	}
	return s.tasks.Postpone(ctx, task.ID, nextCustomCheck(task.CreatedAt, now), message)
}

func (s *CustomUpstreamService) TaskAccount(ctx context.Context, task *CustomAPITask) (*Account, error) {
	return s.accounts.GetByID(ctx, task.AccountID)
}

// Settlement prepares the charge of a succeeded task from what was saved when
// it was created. Nothing of the call that found it finished counts.
func (s *CustomUpstreamService) Settlement(ctx context.Context, task *CustomAPITask) (*OpenAIRecordUsageInput, error) {
	price, err := customAPITaskPriceFromData(task)
	if err != nil {
		return nil, err
	}
	key, deleted, err := s.tasks.Key(ctx, task.APIKeyID)
	if err != nil {
		return nil, err
	}
	if key == nil || key.User == nil {
		return nil, ErrAPIKeyNotFound
	}
	settled := *key
	settled.AgentPricing, settled.FundingLeaseID = task.Data.AgentPricing, task.Data.FundingLeaseID
	if deleted {
		// Its own limits no longer matter, but the owner still pays.
		settled.Quota, settled.RateLimit5h, settled.RateLimit1d, settled.RateLimit7d = 0, 0, 0, 0
	}
	settled.GroupID, settled.Group = task.GroupID, nil
	if task.GroupID != nil {
		if settled.Group, err = s.groups.GetByID(ctx, *task.GroupID); errors.Is(err, ErrGroupNotFound) {
			settled.Group = key.Group
		} else if err != nil {
			return nil, err
		}
	}
	var subscription *UserSubscription
	if task.Data.SubscriptionID > 0 {
		if subscription, err = s.subs.GetByIDIncludeDeleted(ctx, task.Data.SubscriptionID); err != nil {
			return nil, err
		}
	}
	account, err := s.TaskAccount(ctx, task)
	if errors.Is(err, ErrAccountNotFound) {
		account = &Account{ID: task.AccountID, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	} else if err != nil {
		return nil, err
	}
	result := CustomAPIResult(task.Model, task.UpstreamModel, task.Data.Meter)
	result.RequestID = task.BillingRequestID()
	result.PricingTask = &PricingTask{Request: task.Data.Request, CreatedAt: task.CreatedAt, customAPIPrice: price}
	result.Duration = time.Since(task.CreatedAt)
	if task.FinishedAt != nil {
		result.Duration = task.FinishedAt.Sub(task.CreatedAt)
	}
	return &OpenAIRecordUsageInput{
		Result: result, APIKey: &settled, User: settled.User, Account: account, Subscription: subscription,
		InboundEndpoint: task.Data.Endpoint, UpstreamEndpoint: task.Data.Upstream,
		UserAgent: task.Data.UserAgent, IPAddress: task.Data.IP, SessionID: task.Data.SessionID,
		RequestPayloadHash: HashUsageRequestPayload([]byte(result.RequestID)),
		QuotaPlatform:      task.Data.QuotaPlatform, PricingAt: task.CreatedAt,
		ChannelUsageFields: customAPITaskChannelUsageFields(task),
	}, nil
}

func customAPITaskChannelUsageFields(task *CustomAPITask) ChannelUsageFields {
	return ChannelUsageFields{OriginalModel: firstNonEmpty(task.Data.OriginalModel, task.Model), ChannelMappedModel: task.Model}
}

func (s *CustomUpstreamService) CloseTask(ctx context.Context, task *CustomAPITask) error {
	return s.tasks.Close(ctx, task.ID, CustomTaskSettled)
}

// CustomAPIResult turns a measured quantity into the form that usage is
// recorded in.
func CustomAPIResult(model, upstreamModel string, meter CustomAPIMeter) *OpenAIForwardResult {
	result := &OpenAIForwardResult{Model: model, BillingModel: model, UpstreamModel: upstreamModel, CustomMeter: &meter}
	if meter.Kind == CustomAPIPerToken {
		result.Usage = OpenAIUsage{InputTokens: meter.Input, CacheReadInputTokens: meter.Cached, OutputTokens: meter.Output, CacheReadKnown: true}
	}
	return result
}
