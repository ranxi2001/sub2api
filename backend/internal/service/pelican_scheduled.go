package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"golang.org/x/net/html"
)

const CandyPrompt = `在一个黑色的袋子里放有三种口味的糖果，每种糖果有两种不同的形状（圆形和五角星形，不同的形状靠手感可以分辨）。现已知不同口味的糖和不同形状的数量统计如下表。参赛者需要在活动前决定摸出的糖果数目，那么，最少取出多少个糖果才能保证手中同时拥有不同形状的苹果味和桃子味的糖？（同时手中有圆形苹果味匹配五角星桃子味糖果，或者有圆形桃子味匹配五角星苹果味糖果都满足要求）
苹果味 桃子味 西瓜味
圆形 7 9 8
五角星形 7 6 4`

const PelicanDeliveryContract = "所有账号使用相同交付约定：直接返回独立 HTML，不使用 Markdown 代码块或外部依赖。只输出 HTML，不要解释。"

var (
	pelicanHTMLPattern       = regexp.MustCompile(`(?i)<(?:!doctype\s+html|html|svg)[\s/>]`)
	pelicanDoctypePattern    = regexp.MustCompile(`(?i)<!doctype\s+html[\s>]`)
	pelicanFenceStartPattern = regexp.MustCompile("(?im)^[ \\t]*```(?:html|svg|xml)?[ \\t]*\\r?\\n")
)

// Failures that describe the model's output rather than the account; group tests keep
// them as the group's answer instead of trying another account.
const (
	pelicanErrEmptyOutput  = "Model returned empty output"
	pelicanErrCaptureLimit = "Response exceeds 4 MiB capture limit"
	pelicanErrHistoryLimit = "Output exceeds 2 MiB history limit"
	pelicanErrMaxTokens    = "Model output hit max_tokens before finishing"
	pelicanErrRefused      = "Model refused the request"
)

func (s *AccountTestService) RunPelicanBackground(ctx context.Context, accountID int64, model string, cfg *PelicanTestConfig) (*ScheduledTestResult, error) {
	ctx = context.WithValue(ctx, qualityProbeContextKey{}, true)
	// 探针题型不下发题目，直接走门票探针。
	if isOpenAICodexStateProbePlan(cfg) {
		return s.runOpenAICodexStateProbeScheduled(ctx, accountID, model, cfg)
	}
	// Recognize the exact built-in question in legacy HTML plans as well.
	if isBuiltinCandyPlan(cfg) {
		copy := *cfg
		copy.QuestionKind = "candy"
		cfg = &copy

	}
	var ciallo *CialloEvidence
	var dog *DogEvidence
	if cfg.QuestionKind == QualityDogQuestionKind {
		dog = &DogEvidence{CialloEvidence: CialloEvidence{TemplateVersion: dogTemplateVersion, JudgeVersion: dogJudgeVersion}}
		ctx = context.WithValue(ctx, cialloEvidenceKey{}, &dog.CialloEvidence)
	}
	if cfg.QuestionKind == QualityCialloQuestionKind {
		ciallo = &CialloEvidence{TemplateVersion: cialloTemplateVersion, JudgeVersion: cialloJudgeVersion}
		ctx = context.WithValue(ctx, cialloEvidenceKey{}, ciallo)
	}
	started := time.Now()
	// Collect per-sample usage evidence (reasoning tokens) unless the caller
	// already owns a collector (group tests aggregate their own).
	usageCollector := pelicanUsageFromContext(ctx)
	ownCollector := usageCollector == nil
	if ownCollector {
		usageCollector = &pelicanTestUsageCollector{model: model}
		ctx = context.WithValue(ctx, pelicanTestUsageKey{}, usageCollector)
	}
	directOAuth401, directOAuthRevoked401, nativeOAuthTransport := false, false, false
	ctx = withPelicanTestOptions(ctx, pelicanTestOptions{
		directOAuth401:        &directOAuth401,
		directOAuthRevoked401: &directOAuthRevoked401,
		nativeOAuthTransport:  &nativeOAuthTransport,
		qualityBatch:          cfg.QualityBatch,
		testChannel:           cfg.TestChannel,
		observeOnly:           cfg.ProbeMonitor || cfg.Quality != nil && cfg.Quality.Action == QualityActionObserveOnly,
		nonPelicanProbe:       cfg.Quality != nil || cfg.ProbeMonitor || (cfg.QuestionKind != "" && cfg.QuestionKind != "pelican") || isBuiltinCandyPlan(cfg),
	})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := &pelicanRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	c, _ := gin.CreateTestContext(w)
	c.Request = (&http.Request{Header: make(http.Header)}).WithContext(ctx)
	var err error
	if cfg.ProbeMonitor || dog != nil {
		err = s.testDirectProbe(c, accountID, model, cfg)
	} else {
		err = s.TestPelicanAccountConnection(c, accountID, model, intelligenceTestPrompt(cfg), cfg.ReasoningEffort)
	}
	output, message := parsePelicanOutput(w.Body.String())
	if w.overflow {
		output = ""
		message = pelicanErrCaptureLimit
	}
	if err != nil && message == "" {
		message = err.Error()
	}
	if message == "" {
		message = intelligenceTestOutputError(cfg, output)
	}
	// Bounded history storage; never persist a truncated animation as a success.
	if len(output) > 2<<20 {
		output = ""
		message = pelicanErrHistoryLimit
	}
	if ciallo != nil && message == "" && (!ciallo.complete || ciallo.interrupted || ctx.Err() != nil) {
		message = "ciallo_incomplete"
	}
	if dog != nil {
		dog.Complete = message == "" && dog.complete && !dog.interrupted && ctx.Err() == nil && (dog.Protocol == "openai" || dog.Protocol == "chat")
		if !dog.Complete && message == "" {
			message = "dog_incomplete"
		}
	}
	status := "success"
	if message != "" {
		status = "failed"
	}
	finished := time.Now()
	snapshot := *cfg
	snapshot.Ciallo = ciallo
	snapshot.Dog = dog
	snapshot.QualityHTTPStatus, snapshot.Quality429Streak = 0, 0
	if cfg.Quality != nil && status == "failed" && ctx.Err() == nil {
		snapshot.QualityHTTPStatus = c.GetInt("quality_terminal_http_status")
	}
	snapshot.ModelID = model
	snapshot.ActualPrompt = intelligenceTestPrompt(cfg)
	if ownCollector {
		if reasoning, ok := usageCollector.reasoningTokens(); ok {
			snapshot.ReasoningTokens = &reasoning
		}
	}
	return &ScheduledTestResult{DirectOAuth401: directOAuth401, DirectOAuthRevoked401: directOAuthRevoked401, Status: status, ResponseText: output, ErrorMessage: message, LatencyMs: finished.Sub(started).Milliseconds(), StartedAt: started, FinishedAt: finished, PelicanConfig: &snapshot}, nil
}

func (s *ScheduledTestRunnerService) runPelicanPlan(ctx context.Context, plan *ScheduledTestPlan) bool {
	var triggeredAccount *Account
	if plan.TriggerSource == quality5xxSource && s.accountTestSvc != nil {
		var lookupErr error
		triggeredAccount, lookupErr = s.accountTestSvc.accountRepo.GetByID(ctx, plan.AccountID)
		if lookupErr != nil || triggeredAccount == nil {
			return false // Keep the queued signal; no completed run has taken place.
		}
		if triggeredAccount.TempUnschedulableUntil != nil && triggeredAccount.TempUnschedulableUntil.After(time.Now()) {
			return false // Let the native cooldown drain before probing the account again.
		}
	}
	now := time.Now()
	next, err := nextPlanRun(plan, now)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d invalid config: %v", plan.ID, err)
		return false
	}
	if plan.TriggerSource == quality5xxSource && plan.NextRunAt != nil && plan.NextRunAt.After(now) {
		next = *plan.NextRunAt
	}
	roundTime := now
	if plan.NextRunAt != nil {
		roundTime = *plan.NextRunAt
	}
	bank, err := s.accountTestSvc.pelicanBankForPlan(ctx, plan.PelicanConfig, roundTime)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d question bank unavailable: %v", plan.ID, err)
		return false
	}
	// Persisted lease prevents duplicate execution across ticks and server replicas.
	// It also recovers automatically after a process crash.
	until := now.Add(15 * time.Minute).Truncate(time.Microsecond)
	claimed, err := s.planRepo.ClaimPelican(ctx, plan, now, until, next)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d claim failed: %v", plan.ID, err)
	}
	if err != nil || !claimed {
		return false
	}
	// Re-read quota after claiming: the account may have exhausted its quota
	// since template selection or ListDue. Do not turn a skipped run into a
	// quality verdict, or disturb ownership used by later recovery rounds.
	available, quotaErr := s.qualityTemplateQuotaAvailable(ctx, plan)
	if quotaErr != nil || !available {
		logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d account=%d skipped: template quota unavailable", plan.ID, plan.AccountID)
		finishCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		var finishErr error
		if repo, ok := s.planRepo.(QualityQuotaSkipRepository); ok {
			finishErr = repo.FinishQuotaSkippedPelican(finishCtx, plan, until, time.Now())
		} else {
			finishErr = s.planRepo.FinishPelican(finishCtx, plan.ID, until, time.Now())
		}
		if finishErr != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d finish failed: %v", plan.ID, finishErr)
		}
		return false
	}
	// Result-only metadata must not mutate the stored rule or shared plan config.
	snapshot := *plan.PelicanConfig
	if snapshot.PromptMode == PelicanPromptModeRandom {
		snapshot = *bank.freeze(plan.PelicanConfig, "scheduled:"+roundTime.UTC().Format(time.RFC3339Nano), nil)
	}
	snapshot.QualityRestoreDiagnostic = nil
	plan.QualityRestoreDiagnostic = nil
	snapshot.TriggerSource = plan.TriggerSource
	if snapshot.TriggerSource == "" {
		snapshot.TriggerSource = "scheduled"
	}
	applyTriggeredQuality := true
	if triggeredAccount != nil {
		snapshot, applyTriggeredQuality = quality5xxTestConfig(triggeredAccount, plan.ModelID, snapshot)
	}
	plan.PelicanConfig = &snapshot
	// Legacy rules can target API-key accounts, or an account can change type
	// after a rule is saved. Advance the claimed schedule without running a
	// probe or recording a misleading inconclusive quality round.
	if isOpenAICodexStateProbePlan(plan.PelicanConfig) && s.accountTestSvc != nil {
		account, lookupErr := s.accountTestSvc.accountRepo.GetByID(ctx, plan.AccountID)
		ignoreBPS := plan.PelicanConfig.Quality != nil && (plan.PelicanConfig.Quality.Action == QualityActionEnableBPS || plan.PelicanConfig.BPSRecoveryPending)
		if lookupErr != nil || openAICodexStateProbeUnsupportedReason(account, plan.ModelID, ignoreBPS) != "" {
			logger.LegacyPrintf("service.scheduled_test_runner", "state probe plan=%d account=%d skipped: account unavailable or unsupported", plan.ID, plan.AccountID)
			finishCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			if finishErr := s.planRepo.FinishPelican(finishCtx, plan.ID, until, time.Now()); finishErr != nil {
				logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d finish failed: %v", plan.ID, finishErr)
			}
			return false
		}
	}
	// Fallback for queued legacy signals without an immediately applied episode.
	// A 5xx triggers protection; it is not itself a quality verdict.
	if plan.TriggerSource == quality5xxSource && plan.PelicanConfig.Quality != nil &&
		plan.PelicanConfig.Quality.Action == QualityActionRemoveModel && plan.Quality5xxEpisode == 0 && applyTriggeredQuality {
		preCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		preAction, preErr := s.planRepo.ApplyQualityOutcome(preCtx, plan, until, "pending")
		stop()
		if preErr != nil || preAction == "stale_run" || preAction == "account_deleted" {
			return false
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	models := []string{plan.ModelID}
	if len(plan.PelicanConfig.ModelIDs) > 0 {
		models = plan.PelicanConfig.ModelIDs
	}
	results := make([]*ScheduledTestResult, len(models)*plan.PelicanConfig.ParallelCount)
	var randomSamples []*PelicanTestConfig
	var randomQuestionErr error
	var sharedBatch *QualitySharedBatch
	if plan.PelicanConfig.QuestionKind == QualityRandomQuestionKind {
		candidate, _ := ctx.Value(qualitySharedBatchContextKey{}).(*QualitySharedBatch)
		if candidate == nil {
			candidate, randomQuestionErr = newQualitySharedBatch(now)
		}
		repo := s.sharedQualityBatchRepo()
		if repo == nil {
			randomQuestionErr = fmt.Errorf("quality shared batch storage unavailable")
		} else if randomQuestionErr == nil {
			sharedBatch, randomQuestionErr = repo.StartQualityBatch(runCtx, candidate, plan, until)
		}
		if randomQuestionErr == nil {
			randomSamples, randomQuestionErr = sharedQualitySamples(plan.PelicanConfig, sharedBatch)
		}
	}
	// Samples are interleaved by model so each model can start before repeats.
	// Bound upstream concurrency while waiting for every result, even failures.
	jobs := make(chan int, len(results))
	for i := range results {
		jobs <- i
	}
	close(jobs)
	var unsupported sync.Map
	var allowed []string
	var catalogErr error
	if plan.PelicanConfig.Quality != nil {
		allowed, _, catalogErr = s.scheduledSvc.eligibleQualityModels(runCtx, plan)
	}
	var wg sync.WaitGroup
	workers := len(results)
	if workers > 8 {
		workers = 8
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				samplePlan := *plan
				cfg := *plan.PelicanConfig
				samplePlan.ModelID = models[index%len(models)]
				cfg.ModelID = samplePlan.ModelID
				cfg.QualityHTTPStatus, cfg.Quality429Streak = 0, 0
				if randomSamples != nil {
					cfg = *randomSamples[index/len(models)]
					cfg.ModelID = samplePlan.ModelID
					if cfg.QualityBatch != nil {
						evidence := *cfg.QualityBatch
						cfg.QualityBatch = &evidence
					}
				}
				samplePlan.PelicanConfig = &cfg
				if randomQuestionErr != nil {
					results[index] = &ScheduledTestResult{Status: "failed", ErrorMessage: "random_question_generation_failed", StartedAt: time.Now(), FinishedAt: time.Now(), PelicanConfig: &cfg,
						QualityJudgment: &QualityJudgment{Verdict: "unknown", Reason: "random_question_generation_failed"}}
					continue
				}
				_, excluded := unsupported.Load(samplePlan.ModelID)
				if plan.PelicanConfig.Quality != nil && (catalogErr != nil || excluded || !containsString(allowed, samplePlan.ModelID)) {
					reason := "model_unavailable"
					if excluded {
						reason = "model_unsupported"
					}
					if catalogErr != nil {
						reason = "model_catalog_unavailable"
					}
					results[index] = &ScheduledTestResult{Status: "skipped", ErrorMessage: reason, StartedAt: time.Now(), FinishedAt: time.Now(), PelicanConfig: &cfg}
					continue
				}
				result := s.runPelicanSample(runCtx, &samplePlan)
				if plan.PelicanConfig.Quality != nil && result.PelicanConfig.QualityHTTPStatus != http.StatusTooManyRequests && qualityModelUnsupported(result.ErrorMessage) {
					unsupported.Store(samplePlan.ModelID, true)
					persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(runCtx), 3*time.Second)
					persistErr := s.scheduledSvc.rememberUnsupportedQualityModel(persistCtx, plan.AccountID, samplePlan.ModelID)
					persistCancel()
					if persistErr != nil {
						logger.LegacyPrintf("service.scheduled_test_runner", "quality model exclusion could not be saved: account=%d", plan.AccountID)
					}
					result.Status = "skipped"
					result.ErrorMessage = "model_unsupported"
					result.QualityJudgment = nil
				}
				results[index] = result
			}
		}()
	}
	wg.Wait()
	// Persist timeout failures with a fresh context even after the request deadline.
	saveCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	if sharedBatch != nil && randomQuestionErr == nil {
		for _, result := range results {
			result.PlanID = plan.ID
			result.QualityRoundID = until.Format(time.RFC3339Nano)
			result.QualityAction = "comparison_pending"
		}
		applyBatch := applyTriggeredQuality
		if plan.TriggerSource == quality5xxSource && plan.TriggerObservedAt != nil && s.qualityTrigger != nil {
			applyBatch = applyBatch && s.qualityTrigger.signalIsCurrent(plan.AccountID, *plan.TriggerObservedAt)
		}
		run := &QualityBatchRun{Apply: applyBatch, Plan: plan, Until: until, Results: results, Episode: plan.Quality5xxEpisode,
			Trigger: plan.TriggerSource, ObservedAt: plan.TriggerObservedAt}
		if err := s.sharedQualityBatchRepo().CollectQualityBatch(saveCtx, run); err != nil {
			logQualityBatchFailure()
			return false
		}
		// Release worker/concurrency slots before waiting for other accounts.
		// A later tick finalizes this durable run using the original lease/version.
		return true
	}
	if plan.PelicanConfig.Quality != nil && plan.PelicanConfig.Quality.UsesModelResults() {
		plan.QualityModelOutcomes = qualityPlanModelOutcomes(plan, results)
	}
	qualityAction := ""
	roundSaved := false
	if plan.PelicanConfig.Quality != nil {
		qualityAction = "inconclusive"
		freshSignal := true
		if plan.TriggerSource == quality5xxSource && plan.TriggerObservedAt != nil && s.qualityTrigger != nil {
			freshSignal = s.qualityTrigger.signalIsCurrent(plan.AccountID, *plan.TriggerObservedAt)
		}
		if applyTriggeredQuality && freshSignal && (qualityRoundHasResults(results) || plan.PelicanConfig.Quality.Action == QualityActionOpenAITwoFAAdmission) {
			var actionErr error
			outcome := qualityRoundOutcome(results)
			if store, ok := s.planRepo.(Quality429Repository); ok && len(Quality429Models(plan, results)) > 0 {
				qualityAction, actionErr = store.SaveQuality429Round(saveCtx, plan, until, results, outcome)
				if actionErr != nil {
					logger.LegacyPrintf("service.scheduled_test_runner", "quality plan=%d save rate-limit round failed: %v", plan.ID, actionErr)
					return false
				}
				roundSaved = true
			} else {
				qualityAction, actionErr = s.planRepo.ApplyQualityOutcome(saveCtx, plan, until, outcome)
			}
			if actionErr != nil {
				qualityAction = "action_error"
				logger.LegacyPrintf("service.scheduled_test_runner", "quality plan=%d action failed: %v", plan.ID, actionErr)
			}
		}
	}
	succeeded := false
	allSaved := true
	for _, result := range results {
		if roundSaved {
			continue
		}
		result.QualityAction = qualityAction
		if plan.PelicanConfig.Quality != nil {
			result.QualityRoundID = until.Format(time.RFC3339Nano)
			result.PelicanConfig.QualityModelOutcomes = plan.QualityModelOutcomes
			result.PelicanConfig.QualityRestoreDiagnostic = nil
			if qualityAction == "restore_conflict" {
				result.PelicanConfig.QualityRestoreDiagnostic = plan.QualityRestoreDiagnostic
			}
			// A rejected transaction must never advertise uncommitted changes.
			if qualityAction != "action_error" && qualityAction != "action_conflict" && qualityAction != "restore_conflict" && qualityAction != "stale_run" {
				result.PelicanConfig.QualityModelActions = plan.QualityModelActions
			} else {
				result.PelicanConfig.QualityModelActions = nil
			}
		}
		if result.Status == "success" {
			succeeded = true
		}
		saved, saveErr := s.scheduledSvc.saveResult(saveCtx, plan.ID, plan.MaxResults, result)
		allSaved = allSaved && saved
		if saveErr != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d save failed: %v", plan.ID, saveErr)
		}
	}
	if !allSaved {
		// Partial history cannot cover a queued signal. Keep the claimed lease:
		// releasing it would immediately replay probes and quality actions.
		// Persistence-only recovery after lease expiry needs a durable continuation.
		return false
	}
	if cleanup, ok := s.planRepo.(QualityOAuth401Repository); ok {
		evidence := QualityOAuth401Evidence(plan, results)
		deleted, cleanupErr := cleanup.CompleteQualityOAuth401Round(saveCtx, plan, until, evidence)
		if cleanupErr != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "quality OAuth 401 cleanup plan=%d account=%d failed", plan.ID, plan.AccountID)
		}
		if deleted {
			return true // Native deletion cascaded results; do not write them again.
		}
	}
	if succeeded && plan.AutoRecover && plan.PelicanConfig.Quality == nil && !isBuiltinCandyPlan(plan.PelicanConfig) && !isOpenAICodexStateProbePlan(plan.PelicanConfig) {
		s.tryRecoverAccount(saveCtx, plan.AccountID, plan.ID)
	}
	if plan.PelicanConfig.Quality != nil && isBuiltinCandyPlan(plan.PelicanConfig) && applyTriggeredQuality &&
		qualityAction != "stale_run" && qualityAction != "action_error" && qualityAction != "account_deleted" {
		s.reviewDegradationCandyRound(runCtx, plan, until, results)
	}
	finishCtx, finishCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer finishCancel()
	finished := time.Now()
	if plan.TriggerSource == quality5xxSource {
		// The stored rule was validated before claiming. The execution-only
		// question may now be candy even for a state-probe BPS recovery rule.
		following, nextErr := computeNextRun(plan.CronExpression, finished)
		if nextErr != nil {
			return false
		}
		err = s.planRepo.FinishTriggeredQuality(finishCtx, plan, until, finished, following)
	} else {
		err = s.planRepo.FinishPelican(finishCtx, plan.ID, until, finished)
	}
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d finish failed: %v", plan.ID, err)
		return false
	}
	return true
}

// Each sample runs in its own goroutine, outside Gin recovery. Always return a
// result so an upstream adapter or judge panic cannot kill the process or leave
// the persistence loop with a nil entry. Panic values may contain request data.
func (s *ScheduledTestRunnerService) runPelicanSample(ctx context.Context, plan *ScheduledTestPlan) (result *ScheduledTestResult) {
	started := time.Now()
	// Own the result metadata; rule/client evidence is not proof of the input
	// assembled by the answer executor. Probes do not send a question prompt.
	var snapshot PelicanTestConfig
	failure := func(message string) *ScheduledTestResult {
		finished := time.Now()
		return &ScheduledTestResult{Status: "failed", ErrorMessage: message, StartedAt: started, FinishedAt: finished, LatencyMs: finished.Sub(started).Milliseconds(), PelicanConfig: &snapshot}
	}
	defer func() {
		if recover() != nil {
			result = failure("scheduled_test_panic: background sample failed")
			logger.LegacyPrintf("service.scheduled_test_runner", "pelican plan=%d account=%d sample panicked", plan.ID, plan.AccountID)
		}
	}()
	snapshot = *plan.PelicanConfig
	snapshot.ActualPrompt = ""
	if plan.PelicanConfig.QuestionKind == QualityRandomQuestionKind && (plan.PelicanConfig.RandomQuestion == nil || plan.PelicanConfig.Prompt == "" || plan.PelicanConfig.Quality == nil || plan.PelicanConfig.Quality.ExpectedAnswer == "") {
		return failure("random_question_not_prepared")
	}
	if batch := plan.PelicanConfig.QualityBatch; batch != nil && !time.Now().Before(batch.StartDeadline) {
		return failure("quality_batch_start_window_closed")
	}
	if !isOpenAICodexStateProbePlan(plan.PelicanConfig) && ctx.Err() == nil {
		// Retain the assembled invocation input even if the adapter fails or
		// panics before returning evidence; this does not assert delivery.
		snapshot.ActualPrompt = intelligenceTestPrompt(plan.PelicanConfig)
	}
	var err error
	result, err = s.runPelicanAnswer(ctx, plan)
	if err != nil {
		return failure(fmt.Sprint(err))
	}
	if result == nil {
		return failure("scheduled_test_empty_result: background sample returned no result")
	}
	if result.PelicanConfig != nil {
		// The trusted executor's snapshot describes the actual answer call.
		snapshot = *result.PelicanConfig
	}
	result.PelicanConfig = &snapshot
	// 探针题型的结果自带 correct/incorrect/unknown 判定，不经过判题模型。
	if snapshot.QuestionKind == QualityDogQuestionKind {
		result.QualityJudgment = dogJudgment(result)
		return result
	}
	if snapshot.ProbeMonitor && snapshot.QuestionKind == QualityCialloQuestionKind || plan.PelicanConfig.Quality != nil && result.Status == "success" && !isOpenAICodexStateProbePlan(plan.PelicanConfig) {
		var judgment *QualityJudgment
		if plan.PelicanConfig.Quality != nil && plan.PelicanConfig.Quality.Action == QualityActionOpenAITwoFAAdmission {
			judgment = &QualityJudgment{Verdict: "incorrect", Reason: "builtin_admission", AccountID: plan.AccountID}
			if strings.TrimSpace(result.ResponseText) == "21" {
				judgment.Verdict = "correct"
			}
		} else if plan.TriggerSource == quality5xxSource && isBuiltinCandyPlan(plan.PelicanConfig) {
			judgment = &QualityJudgment{Verdict: "incorrect", Reason: "builtin_candy", AccountID: plan.AccountID}
			if CandyAnswerCorrect(result.ResponseText) {
				judgment.Verdict = "correct"
			}
		} else if plan.PelicanConfig.StrictPatrolGroupID > 0 {
			// The strict patrol's candy answer is deterministic (21); grading
			// it needs no judge model and must not depend on one being configured.
			judgment = &QualityJudgment{Verdict: "incorrect", Reason: "builtin_candy", AccountID: plan.AccountID}
			if CandyAnswerCorrect(result.ResponseText) {
				judgment.Verdict = "correct"
			}
		} else if plan.PelicanConfig.QuestionKind == QualityCialloQuestionKind {
			judgment = &QualityJudgment{Kind: QualityCialloQuestionKind, RulesVersion: cialloJudgeVersion, Verdict: "unknown", Reason: "incomplete"}
			if evidence := snapshot.Ciallo; result.Status == "success" && evidence != nil && evidence.complete && !evidence.interrupted && strings.TrimSpace(result.ResponseText) != "" {
				judgment.Verdict, judgment.Reason = "incorrect", "unmatched"
				if matchedCialloGreeting(result.ResponseText) != "" {
					judgment.Verdict, judgment.Reason = "correct", "matched"
				}
			}
		} else if snapshot.ProbeMonitor && snapshot.QuestionKind == QualityRandomQuestionKind {
			judgment = judgeDeepProbe(snapshot.Quality.ExpectedAnswer, result.ResponseText)
		} else if s.judgeQuality != nil {
			judgment = s.judgeQuality(ctx, plan.AccountID, plan.PelicanConfig, result.ResponseText)
		}
		if snapshot.ProbeMonitor && snapshot.QuestionKind == QualityCialloQuestionKind {
			result.QualityJudgment = judgment
			return result
		}
		applyQualityJudgment(result, judgment)
		result.FinishedAt = time.Now()
		if judgment == nil || judgment.Kind != "jev" {
			result.LatencyMs = result.FinishedAt.Sub(result.StartedAt).Milliseconds()
		}
	}
	return result
}

// The generated SSE is captured in memory, so cap it before buffering, not just at persistence.
type pelicanRecorder struct {
	*httptest.ResponseRecorder
	cancel   context.CancelFunc
	overflow bool
}

func (w *pelicanRecorder) Write(data []byte) (int, error) {
	if w.overflow || w.Body.Len()+len(data) > 4<<20 {
		w.overflow = true
		w.cancel()
		return 0, io.ErrShortWrite
	}
	return w.ResponseRecorder.Write(data)
}
func (w *pelicanRecorder) WriteString(data string) (int, error) { return w.Write([]byte(data)) }

func parsePelicanOutput(body string) (string, string) {
	output, message := parseTestSSEOutput(body)
	complete := false
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event TestEvent
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) != nil {
			continue
		}
		if event.Type == "test_complete" {
			complete = event.Success
			if !event.Success && message == "" {
				message = "Generation did not complete successfully"
			}
		}
	}
	if !complete && message == "" {
		message = "Generation stream ended before completion"
	}
	return output, message
}

func isBuiltinCandyPlan(cfg *PelicanTestConfig) bool {
	return cfg != nil && strings.TrimSpace(cfg.Prompt) == strings.TrimSpace(CandyPrompt)
}

// Missing kind preserves HTML validation for saved plans from older versions.
func intelligenceTestPrompt(cfg *PelicanTestConfig) string {
	if cfg.QuestionKind == QualityDogQuestionKind {
		return dogPrompt
	}
	if cfg.QuestionKind == QualityCialloQuestionKind {
		return QualityCialloQuestionKind
	}
	if cfg.Quality != nil {
		return cfg.Prompt + "\n\n只输出最终答案，不要解释。"
	}
	if cfg.QuestionKind == ChannelMonitorV3ProbeQuestionKind {
		// The V1 challenge already asks for the bare number.
		return cfg.Prompt
	}
	contract := PelicanDeliveryContract
	if cfg.QuestionKind == "candy" || isBuiltinCandyPlan(cfg) {
		contract = "只输出最终整数，不要解释。"
	}
	return cfg.Prompt + "\n\n" + contract
}
func intelligenceTestOutputError(cfg *PelicanTestConfig, output string) string {
	if cfg.Quality != nil || cfg.ProbeMonitor || cfg.QuestionKind == QualityDogQuestionKind {
		// Completed answers are graded by the configured model in the runner.
		if strings.TrimSpace(output) == "" {
			return pelicanErrEmptyOutput
		}
		return ""
	}
	if strings.TrimSpace(output) == "" {
		return pelicanErrEmptyOutput
	}
	if cfg.QuestionKind == ChannelMonitorV3ProbeQuestionKind {
		// The V3 prober checks the arithmetic answer itself.
		return ""
	}
	if isBuiltinCandyPlan(cfg) && !CandyAnswerCorrect(output) {
		return "answer_mismatch: expected 21"
	}
	if cfg.QuestionKind != "candy" && !isBuiltinCandyPlan(cfg) {
		if errMsg := pelicanCompleteArtworkError(output); errMsg != "" {
			return errMsg
		}
	}
	return ""
}

func extractPelicanCandidate(output string) (string, bool) {
	for _, fence := range pelicanFenceStartPattern.FindAllStringIndex(output, -1) {
		trimmed := strings.TrimLeft(output[fence[1]:], " \t\r\n")
		if loc := pelicanHTMLPattern.FindStringIndex(trimmed); loc != nil && loc[0] == 0 {
			return trimmed, true
		}
	}
	if loc := pelicanDoctypePattern.FindStringIndex(output); loc != nil {
		return output[loc[0]:], true
	}
	loc := pelicanHTMLPattern.FindStringIndex(output)
	if loc == nil {
		return "", false
	}
	return output[loc[0]:], true
}

// pelicanCompleteArtworkError verifies that a Pelican response contains a
// structurally closed HTML or SVG document rather than a mid-stream truncation.
// It uses the HTML5 tokenizer (without DOM auto-closing) so nested multi-<svg>
// documents, raw <script>/<style> contents, and trailing markdown fences or
// prose after the root closing tag are handled accurately.
func pelicanCompleteArtworkError(output string) string {
	src, ok := extractPelicanCandidate(output)
	if !ok {
		return "Model did not return HTML or SVG"
	}
	headLoc := pelicanHTMLPattern.FindStringIndex(src)
	if headLoc == nil {
		return "Model did not return HTML or SVG"
	}
	head := strings.ToLower(src[headLoc[0]:headLoc[1]])
	isHTMLDoc := strings.HasPrefix(head, "<!doctype") || strings.HasPrefix(head, "<html")

	z := html.NewTokenizer(strings.NewReader(src))
	var (
		sawRootOpen bool
		rootClosed  bool
		htmlDepth   int
		svgDepth    int
		canvasDepth int
		scriptDepth int
		styleDepth  int
	)

	for !rootClosed {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt == html.SelfClosingTagToken {
			z.NextIsNotRawText()
		}
		switch tt {
		case html.StartTagToken:
			nameBytes, _ := z.TagName()
			tag := string(nameBytes)
			if svgDepth > 0 && tag != "script" && tag != "style" {
				z.NextIsNotRawText()
			}
			switch tag {
			case "html":
				if isHTMLDoc {
					sawRootOpen = true
					htmlDepth++
				}
			case "svg":
				if !isHTMLDoc {
					sawRootOpen = true
				}
				svgDepth++
			case "canvas":
				canvasDepth++
			case "script":
				scriptDepth++
			case "style":
				styleDepth++
			}
		case html.SelfClosingTagToken:
			nameBytes, _ := z.TagName()
			switch string(nameBytes) {
			case "html":
				if isHTMLDoc && htmlDepth == 0 {
					return "Model returned truncated HTML (missing </html>)"
				}
			case "svg":
				if !isHTMLDoc && svgDepth == 0 {
					sawRootOpen = true
					rootClosed = true
				}
			}
		case html.EndTagToken:
			nameBytes, _ := z.TagName()
			switch string(nameBytes) {
			case "html":
				if isHTMLDoc {
					if !sawRootOpen || htmlDepth <= 0 {
						return "Model returned truncated HTML (missing </html>)"
					}
					htmlDepth--
					if htmlDepth == 0 {
						rootClosed = true
					}
				}
			case "svg":
				if svgDepth <= 0 {
					return "Model returned incomplete drawing (unclosed <svg> or <canvas>)"
				}
				svgDepth--
				if !isHTMLDoc && sawRootOpen && svgDepth == 0 {
					rootClosed = true
				}
			case "canvas":
				if canvasDepth <= 0 {
					return "Model returned incomplete drawing (unclosed <svg> or <canvas>)"
				}
				canvasDepth--
			case "script":
				if scriptDepth > 0 {
					scriptDepth--
				}
			case "style":
				if styleDepth > 0 {
					styleDepth--
				}
			}
		}
	}

	if !sawRootOpen || !rootClosed {
		if isHTMLDoc {
			return "Model returned truncated HTML (missing </html>)"
		}
		return "Model returned truncated SVG (missing </svg>)"
	}
	if svgDepth != 0 || canvasDepth != 0 {
		return "Model returned incomplete drawing (unclosed <svg> or <canvas>)"
	}
	if scriptDepth != 0 {
		return "Model returned truncated <script> block"
	}
	if styleDepth != 0 {
		return "Model returned truncated <style> block"
	}
	return ""
}
