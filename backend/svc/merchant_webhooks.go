package svc

import (
	"context"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

func (d *ServiceContext) startWebhooks() {
	ctx, cancel := context.WithCancel(context.Background())
	d.stopWebhooks = cancel
	d.webhooksDone = make(chan struct{})
	go func() {
		defer close(d.webhooksDone)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for ctx.Err() == nil {
			op, stop := context.WithTimeout(ctx, 10*time.Second)
			work, err := d.Backoffice.DeliverWebhook(op)
			stop()
			if err != nil && ctx.Err() == nil {
				logx.Errorf("merchant webhook delivery: %v", err)
			}
			if err == nil && work {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}
