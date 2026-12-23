package chainreceipt

import "time"

const (
	PollScan   = "scan"
	PollVerify = "verify"

	PollStarting = "starting"
	PollOK       = "ok"
	PollFailed   = "failed"
	PollStalled  = "stalled"
)

// PollStatus describes the local worker, including successful idle polls.
// It says nothing about finality, whether the tip was reached or RPC reachability.
type PollStatus struct {
	Task, Asset, State                      string
	CheckedAt, LastSuccessAt, LastFailureAt time.Time
}

type pollHealth struct {
	PollStatus
	deadline time.Time
	cycle    time.Duration
}

func newPollHealth(polls []listenerPoll, c ListenerConfig, now time.Time) []pollHealth {
	statuses := make([]pollHealth, len(polls))
	cycle := time.Duration(len(polls)) * (c.OperationTimeout + c.PollInterval)
	for i, p := range polls {
		statuses[i] = pollHealth{PollStatus: PollStatus{Task: p.task, Asset: p.asset, State: PollStarting}, deadline: now.Add(cycle), cycle: cycle}
	}
	return statuses
}

func (p *pollHealth) complete(now time.Time, err error) {
	p.CheckedAt = now
	p.deadline = now.Add(p.cycle)
	if err != nil {
		p.State = PollFailed
		p.LastFailureAt = now
		return
	}
	p.State = PollOK
	p.LastSuccessAt = now
}

// Health never polls the node. A successful poll on another task cannot
// clear an error or extend the deadline of a stalled scan.
func (r *ListenerRuntime) Health(now time.Time) []PollStatus {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []PollStatus
	for _, worker := range r.workers {
		for _, p := range worker {
			status := p.PollStatus
			if now.After(p.deadline) {
				status.State = PollStalled
			}
			out = append(out, status)
		}
	}
	return out
}
