package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/emailguard"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// Task type constants
const (
	TaskTypeTeamInvitation = "team_invitation"
	TaskTypeVerifyCode     = "verify_code"
	TaskTypePasswordReset  = "password_reset"
)

// EmailTask 邮件发送任务
type EmailTask struct {
	verificationKey string
	pending         *emailguard.Reservation
	prepareReset    func(context.Context) (string, string, bool)
	invitation      *teamInviteJob
	Email           string
	SiteName        string
	TaskType        string
	ResetURL        string // Only used for password_reset task type
	Locale          string // Optional Accept-Language locale hint
}

// EmailQueueService 异步邮件队列服务
type EmailQueueService struct {
	emailService *EmailService
	slotMu       sync.Mutex
	preparing    int
	taskChan     chan EmailTask
	wg           sync.WaitGroup
	stopChan     chan struct{}
	workers      int
}

// NewEmailQueueService 创建邮件队列服务
func NewEmailQueueService(emailService *EmailService, workers int) *EmailQueueService {
	if workers <= 0 {
		workers = 3 // 默认3个工作协程
	}

	service := &EmailQueueService{
		emailService: emailService,
		taskChan:     make(chan EmailTask, 100), // 缓冲100个任务
		stopChan:     make(chan struct{}),
		workers:      workers,
	}

	// 启动工作协程
	service.start()

	return service
}

// start 启动工作协程
func (s *EmailQueueService) start() {
	for i := 0; i < s.workers; i++ {
		s.wg.Add(1)
		go s.worker(i)
	}
	logger.LegacyPrintf("service.email_queue", "[EmailQueue] Started %d workers", s.workers)
}

// worker 工作协程
func (s *EmailQueueService) worker(id int) {
	defer s.wg.Done()

	for {
		select {
		case task := <-s.taskChan:
			s.processTask(id, task)
		case <-s.stopChan:
			logger.LegacyPrintf("service.email_queue", "[EmailQueue] Worker %d stopping", id)
			return
		}
	}
}

// processTask 处理任务
func (s *EmailQueueService) processTask(workerID int, task EmailTask) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if task.pending != nil {
		if err := task.pending.Claim(ctx); err != nil {
			logger.LegacyPrintf("service.email_queue", "[EmailQueue] Worker %d skipped unconfirmed or expired task", workerID)
			return
		}
	}
	switch task.TaskType {
	case TaskTypeTeamInvitation:
		if job := task.invitation; job != nil {
			job.run(ctx, s.emailService)
		}
	case TaskTypeVerifyCode:
		if err := s.emailService.sendReservedVerifyCode(ctx, task.Email, task.verificationKey, task.SiteName, task.Locale); err != nil {
			logger.LegacyPrintf("service.email_queue", "[EmailQueue] Worker %d failed to send verify code", workerID)
		}
	case TaskTypePasswordReset:
		if task.prepareReset != nil {
			var ok bool
			task.SiteName, task.ResetURL, ok = task.prepareReset(ctx)
			if !ok {
				return
			}
		}
		if err := s.emailService.sendQueuedPasswordReset(ctx, task.Email, task.SiteName, task.ResetURL, task.Locale); err != nil {
			logger.LegacyPrintf("service.email_queue", "[EmailQueue] Worker %d failed to send password reset", workerID)
		}
	default:
		logger.LegacyPrintf("service.email_queue", "[EmailQueue] Worker %d unknown task type: %s", workerID, task.TaskType)
	}
}

// Reserve channel space before charging Redis. All producers, including
// invitations, use this path. No mutex is held during database or Redis I/O.
func (s *EmailQueueService) enqueue(task EmailTask, prepare func(*EmailTask) error) error {
	s.slotMu.Lock()
	if len(s.taskChan)+s.preparing >= cap(s.taskChan) {
		s.slotMu.Unlock()
		return fmt.Errorf("email queue is full")
	}
	s.preparing++
	s.slotMu.Unlock()

	defer func() { s.slotMu.Lock(); s.preparing--; s.slotMu.Unlock() }()
	if prepare != nil {
		if err := prepare(&task); err != nil {
			return err
		}
	}
	s.taskChan <- task
	return nil
}

func (s *EmailQueueService) enqueueVerifyCode(ctx context.Context, purpose string, userID int64, email, siteName, locale string) (int, error) {
	var countdown int
	task := EmailTask{TaskType: TaskTypeVerifyCode, Email: email, SiteName: siteName, Locale: locale}
	err := s.enqueue(task, func(t *EmailTask) error {
		d, err := s.emailService.reserveEmailCode(ctx, purpose, userID, email, true)
		if err != nil {
			return err
		}
		countdown, t.pending = d.Countdown, d.Pending
		t.verificationKey = email
		if t.pending != nil && purpose == emailTOTP {
			t.verificationKey = totpVerificationKey(userID, email)
		}
		return nil
	})
	return countdown, err
}

// When protected, decide eligibility in the worker. A syntactically valid
// request has the same visible budget and queue effects for any account state.
func (s *EmailQueueService) enqueuePasswordReset(ctx context.Context, email, locale string, prepare func(context.Context) (string, string, bool)) error {
	task := EmailTask{TaskType: TaskTypePasswordReset, Email: email, Locale: locale}
	return s.enqueue(task, func(t *EmailTask) error {
		d, err := s.emailService.reserveEmailCode(ctx, emailRecovery, 0, email, true)
		if err != nil {
			return err
		}
		if d.Pending == nil {
			var ok bool
			t.SiteName, t.ResetURL, ok = prepare(ctx)
			if !ok {
				return ErrUserNotFound
			}
		} else {
			t.pending = d.Pending
			t.prepareReset = prepare
		}
		return nil
	})
}

// Stop 停止队列服务
func (s *EmailQueueService) Stop() {
	close(s.stopChan)
	s.wg.Wait()
	logger.LegacyPrintf("service.email_queue", "%s", "[EmailQueue] All workers stopped")
}
