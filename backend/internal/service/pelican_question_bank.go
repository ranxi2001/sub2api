package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var ErrPelicanBankConflict = infraerrors.Conflict("PELICAN_BANK_CONFLICT", "The question bank has changed. Reload it before saving.")

type PelicanQuestionEntry struct {
	ID       string   `json:"id"`
	Prompt   string   `json:"prompt"`
	Criteria []string `json:"criteria"`
}

type PelicanQuestionBank struct {
	Revision  int64                  `json:"revision"`
	Questions []PelicanQuestionEntry `json:"questions"`
}

type PelicanQuestionBankRepository interface {
	// Zero time selects the latest revision for manual rounds/edits. A nonzero
	// original due time durably pins one revision shared by all scheduled plans;
	// later publications cannot change it. A missing revision pins the built-in bank.
	BankAt(ctx context.Context, at time.Time) (*PelicanQuestionBank, error)
	Publish(ctx context.Context, bank *PelicanQuestionBank) error
}

func (s *AccountTestService) PelicanQuestionBank(ctx context.Context, at time.Time) (*PelicanQuestionBank, error) {
	if s == nil || s.pelicanBank == nil {
		return nil, fmt.Errorf("pelican question bank storage unavailable")
	}
	bank, err := s.pelicanBank.BankAt(ctx, at)
	if err != nil {
		return nil, err
	}
	if bank == nil {
		return builtinPelicanQuestionBank(), nil
	}
	if len(bank.Questions) == 0 {
		return nil, fmt.Errorf("empty stored pelican question bank")
	}
	return bank, nil
}

func validPelicanPrompt(prompt string) bool {
	return prompt != "" && len(prompt) <= 32000 && !strings.ContainsRune(prompt, 0) && prompt != CandyPrompt
}

// Save the entire edit atomically. Only the server can issue new question IDs.
// An edit keeps the existing ID, while the revision identifies the exact text.
func (s *AccountTestService) UpdatePelicanQuestionBank(ctx context.Context, input PelicanQuestionBank) (*PelicanQuestionBank, error) {
	if len(input.Questions) < 1 || len(input.Questions) > 100 {
		return nil, infraerrors.BadRequest("INVALID_PELICAN_BANK", "Expected 1–100 questions")
	}
	current, err := s.PelicanQuestionBank(ctx, time.Time{})
	if err != nil {
		return nil, err
	}
	if input.Revision != current.Revision {
		return nil, ErrPelicanBankConflict
	}
	ids := make(map[string]bool, len(current.Questions))
	for _, q := range current.Questions {
		ids[q.ID] = true
	}
	prompts := make(map[string]bool, len(input.Questions))
	for i := range input.Questions {
		q := &input.Questions[i]
		if q.ID == "" {
			q.ID = uuid.NewString()
		} else if !ids[q.ID] {
			return nil, infraerrors.BadRequest("INVALID_PELICAN_BANK", "Unknown or duplicate question ID")
		}
		delete(ids, q.ID)
		q.Prompt = strings.TrimSpace(q.Prompt)
		if !validPelicanPrompt(q.Prompt) {
			return nil, infraerrors.BadRequest("INVALID_PELICAN_PROMPT", "Enter an SVG prompt of up to 32000 bytes")
		}
		if prompts[q.Prompt] {
			return nil, infraerrors.BadRequest("DUPLICATE_PELICAN_PROMPT", "Each question must have a different prompt")
		}
		prompts[q.Prompt] = true
		criteria := make([]string, 0, len(q.Criteria))
		for _, line := range q.Criteria {
			line = strings.TrimSpace(line)
			if line == "" || slices.Contains(criteria, line) {
				continue
			}
			if len(criteria) == 16 || len(line) > 512 || strings.ContainsAny(line, "\x00\r\n") {
				return nil, infraerrors.BadRequest("INVALID_PELICAN_CRITERIA", "Use at most 16 criteria of up to 512 bytes each")
			}
			criteria = append(criteria, line)
		}
		q.Criteria = criteria
	}
	if slices.EqualFunc(current.Questions, input.Questions, func(a, b PelicanQuestionEntry) bool {
		return a.ID == b.ID && a.Prompt == b.Prompt && slices.Equal(a.Criteria, b.Criteria)
	}) {
		return current, nil
	}
	input.Revision++
	if err := s.pelicanBank.Publish(ctx, &input); err != nil {
		return nil, err
	}
	return &input, nil
}
