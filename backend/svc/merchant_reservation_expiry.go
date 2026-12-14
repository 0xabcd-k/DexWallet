package svc

import (
	"context"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

const merchantExpiryInterval = 5 * time.Second

// Unsigned holds expire even when the corresponding chain endpoint is disabled.
func (d *ServiceContext) startMerchantReservationExpiry() {
	ctx, cancel := context.WithCancel(context.Background())
	d.stopMerchantExpiry = cancel
	d.merchantExpiryDone = make(chan struct{})
	go func() {
		defer close(d.merchantExpiryDone)
		ticker := time.NewTicker(merchantExpiryInterval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			didWork := false
			for _, release := range []func(context.Context) (bool, error){d.Backoffice.ExpireMerchantTONFees, d.Backoffice.ExpireUnsignedCombinedSol, d.Backoffice.ExpireUnsignedCombinedBase} {
				op, stop := context.WithTimeout(ctx, d.Config.DependencyTimeout)
				work, err := release(op)
				stop()
				if err != nil && ctx.Err() == nil {
					logx.Errorf("release unsigned merchant reservation: %v", err)
				}
				didWork = didWork || (work && err == nil)
			}
			if didWork {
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
