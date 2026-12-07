package service

import "context"

// Historical RED jobs overlay old gateway/WS source onto the current test tree.
// Those source blobs still refer to the retired registration seam. Keep this
// compilation-only seam in tests: production has no borrower or registrar, and
// unrelated historical policy regressions always run with borrowing disabled.
// Full historical worktrees retain their original implementation instead.
type AstraTicketLifecycle interface{}

func (*OpenAIGatewayService) UnifiedAstraTicketsEnabled(context.Context) bool { return false }
