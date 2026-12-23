package chainreceipt

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListenerConfig struct {
	PollInterval     time.Duration `json:",default=5s"`
	OperationTimeout time.Duration `json:",default=20s"`
	RetryInterval    time.Duration `json:",default=1m"`
}
type TONListenerConfig = ListenerConfig
type SolanaListenerConfig struct {
	ListenerConfig
	AnchorSlot int64
}

func (c SolanaListenerConfig) Check() error {
	if c.AnchorSlot <= 0 {
		return fmt.Errorf("Solana receipt listener requires a positive finalized anchor slot")
	}
	return c.ListenerConfig.Check()
}
func (c ListenerConfig) Check() error {
	if c.PollInterval < time.Second || c.OperationTimeout <= 0 || c.RetryInterval <= c.OperationTimeout {
		return fmt.Errorf("receipt listener requires poll >= 1s, positive timeout and retry interval exceeding timeout")
	}
	return nil
}

type ListenerRuntime struct {
	cancel  context.CancelFunc
	done    chan struct{}
	mu      sync.Mutex
	workers [][]pollHealth
}
type TONListenerRuntime = ListenerRuntime

func listenerSchema(ctx context.Context, db *sql.DB, version int) error {
	var current int
	var dirty bool
	if err := db.QueryRowContext(ctx, "SELECT version,dirty FROM schema_migrations_business").Scan(&current, &dirty); err != nil {
		return err
	}
	if current < version || dirty {
		return fmt.Errorf("receipt listener requires clean business schema >=%d", version)
	}
	return nil
}

type listenerPoll struct {
	task, asset string
	run         func(context.Context) (bool, error)
}

func parallelPolls(network string, c ListenerConfig, polls ...listenerPoll) *ListenerRuntime {
	workers := make([][]listenerPoll, len(polls))
	for i := range polls {
		workers[i] = polls[i : i+1]
	}
	return runListener(network, c, workers...)
}

// Each worker runs its polls in sequence. TON alternates discovery and
// verification on one worker. The other networks use one worker per poll.
func runListener(network string, c ListenerConfig, workers ...[]listenerPoll) *ListenerRuntime {
	run, cancel := context.WithCancel(context.Background())
	r := &ListenerRuntime{cancel: cancel, done: make(chan struct{}), workers: make([][]pollHealth, len(workers))}
	var group sync.WaitGroup
	for i, polls := range workers {
		r.workers[i] = newPollHealth(polls, c, time.Now())
		group.Add(1)
		go func() {
			defer group.Done()
			for n := 0; run.Err() == nil; n = (n + 1) % len(polls) {
				poll := polls[n]
				op, stop := context.WithTimeout(run, c.OperationTimeout)
				busy, err := poll.run(op)
				stop()
				r.mu.Lock()
				r.workers[i][n].complete(time.Now(), err)
				r.mu.Unlock()
				if err != nil && run.Err() == nil {
					logx.Errorf("%s receipt listener %s %s: %v", network, poll.task, poll.asset, err)
				}
				if busy && err == nil {
					continue
				}
				timer := time.NewTimer(c.PollInterval)
				select {
				case <-run.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}
	go func() { group.Wait(); close(r.done) }()
	return r
}
func (s *TONListener) Start(ctx context.Context, c TONListenerConfig) (*TONListenerRuntime, error) {
	if err := c.Check(); err != nil {
		return nil, err
	}
	if err := listenerSchema(ctx, s.db, 33); err != nil {
		return nil, err
	}
	// Space discovery and verification on the public TON endpoint.
	return runListener("TON", c, []listenerPoll{
		{PollScan, "", func(ctx context.Context) (bool, error) { return false, s.Scan(ctx, c.PollInterval) }},
		{PollVerify, "", func(ctx context.Context) (bool, error) { return false, s.Process(ctx, c.RetryInterval) }},
	}), nil
}
func (s *SolanaListener) Start(ctx context.Context, c SolanaListenerConfig) (*ListenerRuntime, error) {
	if err := c.Check(); err != nil {
		return nil, err
	}
	if err := listenerSchema(ctx, s.db, 34); err != nil {
		return nil, err
	}
	return parallelPolls("Solana", c.ListenerConfig,
		listenerPoll{PollScan, "", func(ctx context.Context) (bool, error) { return s.Scan(ctx, c.AnchorSlot) }},
		listenerPoll{PollVerify, "", func(ctx context.Context) (bool, error) { return s.Process(ctx, c.RetryInterval) }}), nil
}
func (r *ListenerRuntime) Stop() { r.cancel() }
func (r *ListenerRuntime) Wait(ctx context.Context) error {
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
