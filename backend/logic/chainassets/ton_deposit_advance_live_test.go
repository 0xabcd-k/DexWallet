//go:build integration

package chainassets

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/time/rate"
)

// Compare only the W5 execution advance. The payer's signed action, including
// the Jetton transfer funding, stays identical within each asset comparison.
func TestLiveTONDepositAdvance(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_DEPOSIT_ADVANCE") != "1" {
		t.Skip("explicit read-only TON Testnet emulation required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ep := Endpoint{Network: TONTestnet, URL: "https://testnet.tonapi.io", TestUSDTContract: TONDepositTestMaster}
	node, err := New(Config{Timeout: 25 * time.Second, Networks: []Endpoint{ep}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	node.publicTonAPI.SetLimit(rate.Every(2 * time.Second))
	n, _, err := node.tonTestnet()
	if err != nil {
		t.Fatal(err)
	}
	payer, err := node.tonDepositWallet(ctx, n, ep, tonDepositUser)
	if err != nil {
		t.Fatal(err)
	}
	platform, err := node.tonDepositWallet(ctx, n, ep, tonDepositPlatform)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{TONTestnetNative, TONDepositTestUSDT} {
		t.Run(id, func(t *testing.T) {
			var token *tonDepositJetton
			decimals := int32(9)
			if id == TONDepositTestUSDT {
				token, err = node.tonDepositJetton(ctx, n, ep, payer.addr, platform.addr)
				if err != nil {
					t.Fatal(err)
				}
				decimals = tonJettonDecimals
			}
			pay := decimal.New(1, -2)
			at, err := node.tonDepositHead(ctx, n, ep, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			allowance, err := node.tonStorageAllowance(ctx, n, ep, payer, at)
			if err != nil {
				t.Fatal(err)
			}
			blank := make([]byte, 64)
			atoms := pay.Shift(decimals).BigInt()
			deadline := uint32(at.Add(tonRelayValidity).Unix())
			var auth []byte
			probe := func(advance uint32, mustCover bool) decimal.Decimal {
				t.Helper()
				m, err := buildTONRelay(payer, platform, token, atoms, deadline, advance, blank, blank)
				if err != nil {
					t.Fatal(err)
				}
				if auth == nil {
					auth = m.authorization.Hash()
				} else if !bytes.Equal(auth, m.authorization.Hash()) {
					t.Fatal("payer action changed between probes")
				}
				var trace tonDepositTrace
				err = node.request(ctx, n, ep, "/v2/traces/emulate", url.Values{"ignore_signature_check": {"true"}}, map[string]string{"boc": base64.StdEncoding.EncodeToString(m.external.ToBOC())}, &trace)
				if err != nil {
					t.Fatal(err)
				}
				b, err := trace.budget(m, payer, platform, token, pay, at, true)
				if err != nil && (mustCover || !errors.Is(err, errTONW5Advance)) {
					t.Fatal(err)
				}
				remaining := decimal.New(int64(advance), -9).Sub(b.execution)
				if !b.network.IsPositive() || !b.execution.IsPositive() || remaining.IsNegative() != errors.Is(err, errTONW5Advance) {
					t.Fatalf("inconsistent coverage: cost=%s remaining=%s err=%v", b.execution, remaining, err)
				}
				t.Logf("headTime=%d payerSeqno=%d platformSeqno=%d pay=%s advanceNano=%d w5Cost=%s remainder=%s covered=%t throughDeadlineStorage=%s networkCost=%s jettonExcess=%s jettonSenderPaid=%s", at.Unix(), payer.seqno, platform.seqno, pay, advance, b.execution, remaining, err == nil, allowance, b.network, b.excess, b.senderPaid)
				return b.execution
			}
			baselineCost := probe(TONDepositAttachmentNano, true)
			for _, advance := range []uint32{1_000_000, 600_000, 400_000} {
				probe(advance, false)
			}
			candidate := baselineCost.Add(allowance).Shift(9)
			if !candidate.IsInteger() || candidate.GreaterThanOrEqual(decimal.NewFromInt(TONDepositAttachmentNano)) {
				t.Fatal("no smaller integer advance within baseline", candidate)
			}
			probe(uint32(candidate.IntPart()), true)
		})
	}
}
