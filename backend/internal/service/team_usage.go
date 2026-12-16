package service

import (
	"bufio"
	"context"
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

// TeamUsageFilter refers to recorded calls. Daily settlement totals also include
// charges without a request log (e.g. a captured batch) and are kept separate.
type TeamUsageFilter struct {
	Start, End             time.Time
	UserID, KeyID, GroupID int64
	Model                  string
}

type TeamUsageLog struct {
	ID           int64     `json:"id"`
	TeamID       int64     `json:"team_id"`
	UserID       int64     `json:"user_id"`
	Username     string    `json:"username"`
	APIKeyID     int64     `json:"api_key_id"`
	KeyName      string    `json:"key_name"`
	GroupID      int64     `json:"group_id"`
	Model        string    `json:"model"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	CacheTokens  int64     `json:"cache_tokens"`
	TotalCost    float64   `json:"total_cost"`
	ActualCost   float64   `json:"actual_cost"`
	CreatedAt    time.Time `json:"created_at"`
}

type TeamUsagePage struct {
	Items    []TeamUsageLog   `json:"items"`
	Summary  TeamUsageSummary `json:"summary"`
	Total    int64            `json:"total"`
	Page     int              `json:"page"`
	PageSize int              `json:"page_size"`
	Pages    int64            `json:"pages"`
}

type TeamUsageReader interface {
	WalkTeamUsage(context.Context, int64, int64, TeamUsageFilter, func(TeamUsageLog) error) error
	ReadTeamUsage(context.Context, int64, int64, TeamUsageFilter, pagination.PaginationParams) (*TeamUsagePage, error)
}

func (s *TeamService) TeamUsage(ctx context.Context, teamID, actor int64, f TeamUsageFilter, p pagination.PaginationParams) (*TeamUsagePage, error) {
	reader, err := s.prepareTeamUsage(ctx, teamID, actor, &f)
	if err != nil {
		return nil, err
	}
	return reader.ReadTeamUsage(ctx, teamID, actor, f, p)
}

func (s *TeamService) prepareTeamUsage(ctx context.Context, teamID, actor int64, f *TeamUsageFilter) (TeamUsageReader, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	if _, err := s.teamRepo.GetTeamByID(ctx, teamID); err != nil {
		return nil, err
	}
	member, err := s.teamRepo.GetMember(ctx, teamID, actor)
	if err != nil {
		return nil, err
	}
	if member == nil || member.Status != TeamMemberStatusActive {
		return nil, ErrTeamNotMember
	}
	if member.Role != TeamRoleOwner && member.Role != TeamRoleAdmin {
		if f.UserID != 0 && f.UserID != actor {
			return nil, ErrTeamForbidden
		}
		f.UserID = actor
	}
	f.Start, f.End, err = normalizeTeamUsageWindow(f.Start, f.End)
	if err != nil {
		return nil, err
	}
	f.Model = strings.TrimSpace(f.Model)
	if f.UserID < 0 || f.KeyID < 0 || f.GroupID < 0 || len(f.Model) > 256 {
		return nil, teamInvalidInput("invalid usage filter")
	}
	reader, ok := s.teamRepo.(TeamUsageReader)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	return reader, nil
}

// ExportTeamUsage reuses the member scope and filter validation from the list.
// The repository streams a single ordered query so pages cannot shift during export.
func (s *TeamService) ExportTeamUsage(ctx context.Context, teamID, actor int64, f TeamUsageFilter, dst io.Writer) error {
	reader, err := s.prepareTeamUsage(ctx, teamID, actor, &f)
	if err != nil {
		return err
	}
	header := []string{"time_utc", "team_id", "user_id", "username", "key_id", "key_name", "group_id", "model", "input_tokens", "output_tokens", "cache_tokens", "standard_usd", "actual_usd"}
	return writeTeamCSV(dst, header, func(w *csv.Writer) error {
		return reader.WalkTeamUsage(ctx, teamID, actor, f, func(row TeamUsageLog) error {
			return w.Write([]string{row.CreatedAt.UTC().Format(time.RFC3339Nano), teamCSVInt(row.TeamID), teamCSVInt(row.UserID), teamCSVText(row.Username),
				teamCSVInt(row.APIKeyID), teamCSVText(row.KeyName), teamCSVInt(row.GroupID), teamCSVText(row.Model),
				teamCSVInt(row.InputTokens), teamCSVInt(row.OutputTokens), teamCSVInt(row.CacheTokens), teamCSVAmount(row.TotalCost), teamCSVAmount(row.ActualCost)})
		})
	})
}

type TeamWalletExportReader interface {
	WalkTeamLedger(context.Context, int64, int64, func(TeamWalletLedgerEntry) error) error
}

func (s *TeamService) ExportTeamLedger(ctx context.Context, team, actor int64, dst io.Writer) error {
	if err := s.ensureEnabled(ctx); err != nil {
		return err
	}
	reader, ok := s.teamRepo.(TeamWalletExportReader)
	if !ok {
		return ErrServiceUnavailable
	}
	header := []string{"time_utc", "team_id", "entry_id", "action", "actor_id", "actor_name", "amount_usd", "team_balance_usd", "reference", "note"}
	return writeTeamCSV(dst, header, func(w *csv.Writer) error {
		return reader.WalkTeamLedger(ctx, team, actor, func(e TeamWalletLedgerEntry) error {
			if e.Action == TeamWalletActionAdminAdjust {
				e.ActorUsername = "admin"
			}
			return w.Write([]string{e.CreatedAt.UTC().Format(time.RFC3339Nano), teamCSVInt(e.TeamID), teamCSVInt(e.ID), teamCSVText(e.Action),
				teamCSVInt(e.ActorUserID), teamCSVText(e.ActorUsername), teamCSVAmount(e.Amount), teamCSVAmount(e.TeamBalanceAfter), teamCSVText(e.RefID), teamCSVText(e.Note)})
		})
	})
}

func teamCSVInt(v int64) string      { return strconv.FormatInt(v, 10) }
func teamCSVAmount(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func writeTeamCSV(dst io.Writer, header []string, write func(*csv.Writer) error) error {
	buf := bufio.NewWriter(dst)
	if _, err := buf.WriteString("\uFEFF"); err != nil {
		return err
	}
	w := csv.NewWriter(buf)
	w.UseCRLF = true
	if err := w.Write(header); err != nil {
		return err
	}
	if err := write(w); err != nil {
		return err
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}
	return buf.Flush()
}

// Prevent a spreadsheet from interpreting user-supplied text as a formula.
func teamCSVText(raw string) string {
	trimmed := strings.TrimLeftFunc(raw, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) || c == '\uFEFF' })
	if len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + raw
	}
	return raw
}
