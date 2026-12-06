package svc

import (
	"context"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

const tonFeeExpiryInterval = 5 * time.Second

// Unsigned holds must be released even when the TON endpoint is disabled.
func (d *ServiceContext) startTONFeeExpiry() {
	ctx, cancel := context.WithCancel(context.Background())
	d.stopTONFees = cancel
	d.tonFeesDone = make(chan struct{})
	go func() {
		defer close(d.tonFeesDone)
		ticker := time.NewTicker(tonFeeExpiryInterval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			op, stop := context.WithTimeout(ctx, d.Config.DependencyTimeout)
			work, err := d.Backoffice.ExpireMerchantTONFees(op)
			stop()
			if err != nil && ctx.Err() == nil {
				logx.Errorf("release unsigned TON merchant fees: %v", err)
			}
			if work && err == nil {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
