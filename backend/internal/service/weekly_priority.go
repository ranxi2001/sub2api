package service

import (
	"context"
	"errors"
	"log"
	"math"
	"strconv"
	"time"
)

type WeeklyConfig struct {
	Enabled   bool  `json:"enabled"`
	Primary   int64 `json:"primary"`
	Backup    int64 `json:"backup"`
	Threshold int   `json:"threshold"`
	Revision  int   `json:"revision"`
}
type WeeklyState struct {
	WeeklyConfig
	Until      *time.Time `json:"until"`
	Checked    *time.Time `json:"checked"`
	Changed    *time.Time `json:"changed"`
	Reason     string     `json:"reason"`
	Transition string     `json:"transition"`
}
type WeeklyAccount struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Priority int    `json:"priority"`
	Used     string `json:"used"`
	Reset    string `json:"reset"`
	Updated  string `json:"updated"`
	Pause    string `json:"pause"`
}
type WeeklyPanel struct {
	WeeklyState
	Accounts []WeeklyAccount `json:"accounts"`
}

var ErrWeekly = errors.New("invalid or concurrent weekly priority change")

type WeeklyStore interface {
	WeeklyPriority(context.Context, *WeeklyConfig, int64) (WeeklyPanel, error)
}

func (s *adminServiceImpl) WeeklyPriority(ctx context.Context, c *WeeklyConfig, actor int64) (WeeklyPanel, error) {
	r, ok := s.accountRepo.(WeeklyStore)
	if !ok {
		return WeeklyPanel{}, errors.New("weekly storage unavailable")
	}
	return r.WeeklyPriority(ctx, c, actor)
}
func (s *SchedulerSnapshotService) startWeeklyPriority() {
	r, ok := s.accountRepo.(WeeklyStore)
	if !ok {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		timer := time.NewTicker(time.Minute)
		defer timer.Stop()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, err := r.WeeklyPriority(ctx, nil, 0)
			cancel()
			if err != nil {
				log.Print("weekly priority check failed")
			}
			select {
			case <-s.stopCh:
				return
			case <-timer.C:
			}
		}
	}()
}

// Zero means no change. Hold a triggered pair until the recorded window ends.
func (s *WeeklyState) Target(a WeeklyAccount, now time.Time) int {
	s.Checked = &now
	if !s.Enabled {
		s.Reason = "已关闭，保留当前优先级"
		return 0
	}
	if s.Until != nil {
		if now.Before(*s.Until) {
			s.Reason = "本周期已触发分流"
			return 1
		}
		s.Until = nil
		s.Reason = "七天周期已结束"
		return 2
	}
	pct, e := strconv.ParseFloat(a.Used, 64)
	reset, e1 := time.Parse(time.RFC3339Nano, a.Reset)
	stamp, e2 := time.Parse(time.RFC3339Nano, a.Updated)
	if e != nil || e1 != nil || e2 != nil || math.IsNaN(pct) || pct < 0 || pct > 100 || stamp.After(now.Add(2*time.Minute)) || now.Sub(stamp) > 24*time.Hour || !reset.After(now) || reset.Sub(stamp) > 169*time.Hour {
		s.Reason = "快照缺失、过期或异常，保持原优先级"
		return 0
	}
	if pct >= float64(s.Threshold) {
		s.Until = &reset
		s.Reason = "七天用量已达到阈值"
		return 1
	}
	s.Reason = "七天用量低于阈值"
	return 2
}
