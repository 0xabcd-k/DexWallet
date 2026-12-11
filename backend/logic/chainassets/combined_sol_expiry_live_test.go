//go:build integration

package chainassets

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/mr-tron/base58"
)

// Read-only archive verification. Sign an expired Devnet message offline. This
// test never submits it, requires no funded account and performs no settlement.
func TestCombinedSolExpiryDevnetHistory(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_SOL_EXPIRY_HISTORY") != "1" {
		t.Skip("explicit Devnet archival reads required")
	}
	const slot, valid = 531833923, 518860532
	const hash = "B4AGNck96c6t2Grp5yU2b8Msqn6yYpzypXX7vF5U99MN"
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sender, userKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	recipient, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	route := solanaDepositRoute{payer: [32]byte(pub), recipient: [32]byte(recipient)}
	h, _ := base58.Decode(hash)
	msg := route.nativeMessage([32]byte(sender), h, 210000, solPaymentMemo("00000000000000000000000000000001", "04677764173951804"))
	signature := base58.Encode(ed25519.Sign(key, msg))
	if !ed25519.Verify(sender, msg, ed25519.Sign(userKey, msg)) {
		t.Fatal("invalid offline user signature")
	}
	s, err := New(Config{Timeout: 15 * time.Second, Networks: []Endpoint{{Network: SolanaDevnet, URL: "https://api.devnet.solana.com"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	var scan SolExpiryScan
	retries := 0
	for !scan.Complete() {
		next, err := s.ScanCombinedSolExpiry(ctx, signature, hash, slot, valid, scan)
		if err != nil {
			var transport net.Error
			if retries >= 2 || ctx.Err() != nil || !(errors.As(err, &transport) || errors.Is(err, upstreamHTTPStatus(http.StatusTooManyRequests))) {
				t.Fatal(err)
			}
			retries++
			t.Logf("archive unavailable after slot %d, resuming: %v", scan.CheckedSlot, err)
			time.Sleep(10 * time.Second)
			continue
		}
		retries = 0
		scan = next
		t.Logf("checked through slot=%d height=%d", scan.CheckedSlot, scan.CheckedHeight)
	}
	t.Logf("offline signature %s finalized scan %+v", signature, scan)
}
