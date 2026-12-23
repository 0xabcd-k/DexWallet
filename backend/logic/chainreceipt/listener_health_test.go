package chainreceipt

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestListenerHealth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := ListenerConfig{PollInterval: time.Second, OperationTimeout: 2 * time.Second}
		firstScan := true
		runtime := runListener("test", c, []listenerPoll{
			{PollScan, "", func(context.Context) (bool, error) {
				if firstScan {
					firstScan = false
					return false, errors.New("scan failed")
				}
				return false, nil
			}},
			{PollVerify, "", func(context.Context) (bool, error) { return false, nil }},
		})
		defer runtime.Stop()
		synctest.Wait()
		start := time.Now()
		if s := runtime.Health(start); s[0].State != PollFailed || s[1].State != PollStarting || !s[0].LastSuccessAt.IsZero() {
			t.Fatal(s)
		}
		time.Sleep(c.PollInterval)
		synctest.Wait()
		if s := runtime.Health(time.Now()); s[0].State != PollFailed || s[1].State != PollOK {
			t.Fatal("verification cleared scan failure", s)
		}
		time.Sleep(c.PollInterval)
		synctest.Wait()
		s := runtime.Health(time.Now())
		if s[0].State != PollOK || !s[0].LastFailureAt.Equal(start) || !s[0].LastSuccessAt.Equal(time.Now()) {
			t.Fatal("scan recovery", s)
		}
	})
}

func TestParallelListenerStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := ListenerConfig{PollInterval: time.Second, OperationTimeout: 2 * time.Second}
		blocked := make(chan struct{})
		runtime := parallelPolls("test", c,
			listenerPoll{PollScan, "ETH", func(context.Context) (bool, error) { <-blocked; return false, nil }},
			listenerPoll{PollScan, "USDC", func(context.Context) (bool, error) { return false, nil }})
		defer runtime.Stop()
		defer close(blocked)
		time.Sleep(c.OperationTimeout + c.PollInterval + time.Millisecond)
		synctest.Wait()
		s := runtime.Health(time.Now())
		if len(s) != 2 || s[0].Asset != "ETH" || s[0].State != PollStalled || s[1].State != PollOK {
			t.Fatal("an active token scan masked the stalled worker", s)
		}
	})
}
