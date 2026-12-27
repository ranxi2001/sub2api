package service

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

const scheduledTestDefaultMaxWorkers = 10

const (
	scheduledTestRunnerLeaderLockKey = "scheduled_test:runner"
	// Bounded above runDuePlans' 5-minute context so a crashed holder expires cleanly.
	scheduledTestRunnerLeaderLockTTL = 6 * time.Minute
)

// ScheduledTestRunnerService periodically scans due test plans and executes them.
type ScheduledTestRunnerService struct {
	probeMu        sync.Mutex
	probeActive    int
	oauth429Repo   OAuth429Repository
	oauth429Slots  qualityJudgeSlots
	oauth429Cancel context.CancelFunc
	oauth429WG     sync.WaitGroup
	oauth429Start  sync.Once
	planRepo       ScheduledTestPlanRepository
	scheduledSvc   *ScheduledTestService
	accountTestSvc *AccountTestService
	rateLimitSvc   *RateLimitService
	cfg            *config.Config
	judgeQuality   func(context.Context, int64, *PelicanTestConfig, string) *QualityJudgment
	runPelican     func(context.Context, int64, string, *PelicanTestConfig) (*ScheduledTestResult, error)
	// groupTests runs the Pelican group tests on the same tick; nil disables them.
	groupTests   *PelicanGroupTestService
	candyMonitor *ChannelMonitorV2CandyService

	qualityTrigger *quality5xxTrigger
	triggerCancel  context.CancelFunc
	triggerWG      sync.WaitGroup
	planSlots      chan struct{}
	lockCache      LeaderLockCache
	db             *sql.DB
	instanceID     string
	cron           *cron.Cron
	startOnce      sync.Once
	stopOnce       sync.Once
}

// NewScheduledTestRunnerService creates a new runner.
func NewScheduledTestRunnerService(
	planRepo ScheduledTestPlanRepository,
	scheduledSvc *ScheduledTestService,
	accountTestSvc *AccountTestService,
	rateLimitSvc *RateLimitService,
	cfg *config.Config,
) *ScheduledTestRunnerService {
	return &ScheduledTestRunnerService{
		planRepo:       planRepo,
		planSlots:      make(chan struct{}, scheduledTestDefaultMaxWorkers),
		scheduledSvc:   scheduledSvc,
		accountTestSvc: accountTestSvc,
		rateLimitSvc:   rateLimitSvc,
		cfg:            cfg,
		runPelican:     accountTestSvc.RunPelicanBackground,
		instanceID:     uuid.NewString(),
	}
}

// SetLeaderLock injects cross-instance mutual exclusion so blue/green workers
// or multi-replica deployments never execute the same due test plan twice.
func (s *ScheduledTestRunnerService) SetLeaderLock(lockCache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.lockCache = lockCache
	s.db = db
}

// Start begins the cron ticker (every minute).
func (s *ScheduledTestRunnerService) Start() {
	if s == nil {
		return
	}
	s.startOnce.Do(func() {
		s.startQualityTriggers()
		s.StartOAuth429Worker()
		loc := time.Local
		if s.cfg != nil {
			if parsed, err := time.LoadLocation(s.cfg.Timezone); err == nil && parsed != nil {
				loc = parsed
			}
		}

		c := cron.New(cron.WithParser(scheduledTestCronParser), cron.WithLocation(loc))
		c.Schedule(cron.Every(time.Second), cron.FuncJob(s.runProbeTick))
		_, err := c.AddFunc("* * * * *", func() { s.runScheduled() })
		if err != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] not started (invalid schedule): %v", err)
			return
		}
		s.cron = c
		s.cron.Start()
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] started (tick=every minute)")
	})
}

// Stop gracefully shuts down the cron scheduler.
func (s *ScheduledTestRunnerService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		if s.oauth429Cancel != nil {
			s.oauth429Cancel()
			s.oauth429WG.Wait()
		}
		if s.qualityTrigger != nil && s.qualityTrigger.queue != nil {
			defer func() { _ = s.qualityTrigger.queue.Close() }()
		}
		if s.triggerCancel != nil {
			s.triggerCancel()
			s.triggerWG.Wait()
		}
		if s.cron != nil {
			ctx := s.cron.Stop()
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
				logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] cron stop timed out")
			}
		}
	})
}

func (s *ScheduledTestRunnerService) runScheduled() {
	// Delay 10s so execution lands at ~:10 of each minute instead of :00.
	time.Sleep(10 * time.Second)
	s.runDuePlans()
}

func (s *ScheduledTestRunnerService) runDuePlans() {
	lockCtx, lockCancel := context.WithTimeout(context.Background(), 2*time.Second)
	release, ok := tryAcquireSingletonLeaderLock(lockCtx, s.lockCache, s.db, scheduledTestRunnerLeaderLockKey, s.instanceID, scheduledTestRunnerLeaderLockTTL)
	lockCancel()
	if !ok {
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	now := time.Now()
	s.finalizeQualityBatches(ctx)
	if s.scheduledSvc != nil && s.scheduledSvc.resultRepo != nil {
		if err := s.scheduledSvc.resultRepo.PruneExpiredPelican(ctx, now.Add(-7*24*time.Hour)); err != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "pelican history cleanup failed: %v", err)
		}
	}
	s.groupTests.Cleanup(ctx, now)
	// Group tests run beside the account plans rather than after them.
	var groupRuns sync.WaitGroup
	groupRuns.Add(4)
	go func() { defer groupRuns.Done(); s.accountTestSvc.runDueVideoReadProbes(ctx, now) }()
	go func() { defer groupRuns.Done(); s.runDomesticRouteProbes(ctx) }()
	go func() { defer groupRuns.Done(); s.candyMonitor.RunDue(ctx, now) }()
	go func() {
		defer groupRuns.Done()
		s.groupTests.RunDue(ctx, now)
	}()
	defer groupRuns.Wait()
	// Group rules cover accounts that started matching since the last tick.
	if created, err := s.scheduledSvc.SyncQualityTemplates(ctx); err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] quality template sync error: %v", err)
	} else if created > 0 {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] quality templates added %d rules", created)
	}
	// The strict quality patrol follows group membership changes the same way.
	if err := s.scheduledSvc.SyncProbeMonitor(ctx); err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "probe sync: %v", err)
	}
	if err := s.scheduledSvc.SyncStrictQualityPatrol(ctx); err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] strict quality patrol sync error: %v", err)
	}
	plans, err := s.planRepo.ListDue(ctx, now)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] ListDue error: %v", err)
		return
	}
	if len(plans) == 0 {
		return
	}

	logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] found %d due plans", len(plans))
	for _, plan := range plans {
		if plan.PelicanConfig != nil && plan.PelicanConfig.QuestionKind == QualityRandomQuestionKind {
			batch, batchErr := newQualitySharedBatch(now)
			if batchErr == nil {
				ctx = context.WithValue(ctx, qualitySharedBatchContextKey{}, batch)
			}
			break
		}
	}

	sem := make(chan struct{}, scheduledTestDefaultMaxWorkers)
	var wg sync.WaitGroup

	for _, plan := range plans {
		sem <- struct{}{}
		wg.Add(1)
		go func(p *ScheduledTestPlan) {
			defer wg.Done()
			defer func() { <-sem }()
			s.runOnePlan(ctx, p)
		}(plan)
	}

	wg.Wait()
	s.finalizeQualityBatches(ctx)
}

func (s *ScheduledTestRunnerService) runOnePlan(ctx context.Context, plan *ScheduledTestPlan) (completed bool) {
	if s.planSlots != nil {
		select {
		case s.planSlots <- struct{}{}:
			defer func() { <-s.planSlots }()
		case <-ctx.Done():
			return false
		}
	}
	ctx = context.WithValue(ctx, qualityProbeContextKey{}, true)
	// Background plans do not run under the HTTP recovery middleware.
	defer func() {
		if recover() != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "scheduled plan=%d account=%d panicked", plan.ID, plan.AccountID)
		}
	}()
	if plan.PelicanConfig != nil {
		return s.runPelicanPlan(ctx, plan)
	}
	result, err := s.accountTestSvc.RunTestBackground(ctx, plan.AccountID, plan.ModelID)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d RunTestBackground error: %v", plan.ID, err)
		return false
	}

	saved, saveErr := s.scheduledSvc.saveResult(ctx, plan.ID, plan.MaxResults, result)
	if saveErr != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d SaveResult error: %v", plan.ID, saveErr)
	}
	if !saved {
		return false
	}
	if result.Status == "success" {
		result.grokRecovery.complete(ctx, s.accountTestSvc.accountRepo)
	}

	// Auto-recover account if test succeeded and auto_recover is enabled.
	if result.Status == "success" && plan.AutoRecover {
		s.tryRecoverAccount(ctx, plan.AccountID, plan.ID, result.grokRecovery)
	}

	nextRun, err := computeNextRun(plan.CronExpression, time.Now())
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d computeNextRun error: %v", plan.ID, err)
		return false
	}

	if err := s.planRepo.UpdateAfterRun(ctx, plan.ID, time.Now(), nextRun); err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d UpdateAfterRun error: %v", plan.ID, err)
	}
	return true
}

// tryRecoverAccount attempts to recover an account from recoverable runtime state.
func (s *ScheduledTestRunnerService) tryRecoverAccount(ctx context.Context, accountID int64, planID int64, grokRecovery ...*grokTestRecovery) {
	if s.rateLimitSvc == nil {
		return
	}

	// Grok's observer owns the generation-fenced recovery. Broad recovery here
	// would clear a newer 429 or an exhausted-200 observation after saving.
	recovery, err := s.rateLimitSvc.RecoverAccountState(ctx, accountID, AccountRecoveryOptions{
		preserveGrokScopedBlocks: true,
		preserveGrokRuntimeState: len(grokRecovery) > 0 && grokRecovery[0] != nil && grokRecovery[0].observed,
	})
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d auto-recover failed: %v", planID, err)
		return
	}
	if recovery == nil {
		return
	}

	if recovery.ClearedError {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d auto-recover: account=%d recovered from error status", planID, accountID)
	}
	if recovery.ClearedRateLimit {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d auto-recover: account=%d cleared rate-limit/runtime state", planID, accountID)
	}
}
