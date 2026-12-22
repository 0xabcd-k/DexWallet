package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
)

// A workbench link names the object, never its position in a moving queue.
// For versioned applications, a newer submission must not replace the one opened.
type QueuePage struct {
	Page     int64
	FocusIdx string
	Version  int64
}

func (s *Service) adminFocus(ctx context.Context, a Actor, q QueuePage, realm Realm) (int64, error) {
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return 0, err
	}
	if q.Page < 1 || q.Page > 1000000 || q.Version < 0 {
		return 0, apperror.New(apperror.InvalidArgument, nil)
	}
	if q.FocusIdx == "" && q.Version == 0 {
		return 0, nil
	}
	id, err := s.Decode(realm, q.FocusIdx)
	if err != nil || id <= 0 || q.Page != 1 || (realm == MerchantProfile) != (q.Version > 0) {
		return 0, apperror.New(apperror.InvalidArgument, err)
	}
	return id, nil
}
