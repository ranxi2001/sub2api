//go:build integration

package service

import (
	"context"
	"time"
)

// Integration bridges use the real bank, scheduler, leases and history writers.
// Only account routing and execution are replaced with offline fixtures.
func NewPelicanBankRunnerForTesting(scheduled *ScheduledTestService, bank PelicanQuestionBankRepository,
	execute func(context.Context, int64, string, *PelicanTestConfig) (*ScheduledTestResult, error),
) *ScheduledTestRunnerService {
	return &ScheduledTestRunnerService{
		planRepo:       scheduled.planRepo,
		scheduledSvc:   scheduled,
		accountTestSvc: &AccountTestService{pelicanBank: bank},
		runPelican:     execute,
	}
}

func NewPelicanBankGroupRunnerForTesting(repo PelicanGroupTestRepository, groups GroupRepository, bank PelicanQuestionBankRepository, account *Account,
	execute func(context.Context, int64, string, *PelicanTestConfig) (*ScheduledTestResult, error),
) *PelicanGroupTestService {
	return &PelicanGroupTestService{
		repo:       repo,
		groups:     groups,
		testSvc:    &AccountTestService{pelicanBank: bank},
		router:     pelicanBankIntegrationRouter{account: account},
		runAccount: execute,
		now:        time.Now,
	}
}

type pelicanBankIntegrationRouter struct{ account *Account }

func (r pelicanBankIntegrationRouter) route(_ context.Context, _ *Group, model string, _ map[int64]struct{}) (*pelicanGroupRoute, error) {
	return &pelicanGroupRoute{account: r.account, model: model, release: func() {}}, nil
}

func (s *ScheduledTestRunnerService) RunPelicanBankPlanForTesting(ctx context.Context, plan *ScheduledTestPlan) bool {
	return s.runOnePlan(ctx, plan)
}

func (s *PelicanGroupTestService) RunPelicanBankPlanForTesting(ctx context.Context, plan *PelicanGroupTestPlan, now time.Time) {
	s.runScheduled(ctx, plan, now)
}

func NewPelicanBankServiceForTesting(bank PelicanQuestionBankRepository) *AccountTestService {
	return &AccountTestService{pelicanBank: bank}
}
