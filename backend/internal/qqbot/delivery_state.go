package qqbot

import (
	"context"
	"errors"
)

var errQQReplyDeliveryClaimed = errors.New("QQ reply delivery was already claimed")

// claimQQReplyDelivery persists the no-replay boundary before the external POST.
// An uncertain result remains fenced because QQ message creation is not transactional.
func (s *Service) claimQQReplyDelivery(ctx context.Context, jobID string, seq int) (bool, error) {
	if s.db == nil {
		return false, ErrDisabled
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO qq_bot_job_deliveries(job_id,msg_seq) VALUES($1,$2) ON CONFLICT(job_id,msg_seq) DO NOTHING`, jobID, seq)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func qqDeliverySequence(body any) int {
	message, ok := body.(map[string]any)
	if !ok {
		return 1
	}
	sequence, ok := message["msg_seq"].(int)
	if !ok || sequence < 1 {
		return 1
	}
	return sequence
}

func isQQDuplicateDelivery(err error) bool {
	var failure *qqRequestError
	if !errors.As(err, &failure) {
		return false
	}
	// QQ duplicate-message responses use a 400-series business code. The
	// structured code is stable evidence even though QQ omits the request body.
	return failure.Code == 40054005
}
