//go:build integration

package chainassets

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
	"golang.org/x/time/rate"
)

// Compare only the W5 execution advance. The payer's signed action, including
// the Jetton transfer funding, stays identical within each asset comparison.
func TestLiveTONDepositAdvance(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_DEPOSIT_ADVANCE") != "1" {
		t.Skip("explicit read-only TON Testnet emulation required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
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
			rent, err := node.tonStorageAllowance(ctx, n, ep, payer, at, nil)
			if err != nil {
				t.Fatal(err)
			}
			blank := make([]byte, 64)
			atoms := pay.Shift(decimals).BigInt()
			deadline := uint32(at.Add(tonRelayValidity).Unix())
			var auth []byte
			probe := func(advance uint32, mustCover bool) (tonDepositMessage, tonDepositBudget) {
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
				trace, err := node.emulateTONDeposit(ctx, n, ep, m)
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
				t.Logf("headTime=%d payerSeqno=%d platformSeqno=%d pay=%s advanceNano=%d w5Cost=%s remainder=%s covered=%t throughDeadlineStorage=%s networkCost=%s jettonExcess=%s jettonSenderPaid=%s", at.Unix(), payer.seqno, platform.seqno, pay, advance, b.execution, remaining, err == nil, rent.w5, b.network, b.excess, b.senderPaid)
				return m, b
			}
			_, baseline := probe(TONDepositAttachmentNano, true)
			for _, advance := range []uint32{1_000_000, 600_000, 400_000} {
				probe(advance, false)
			}
			candidate := baseline.execution.Add(rent.w5).Shift(9)
			if !candidate.IsInteger() || candidate.GreaterThanOrEqual(decimal.NewFromInt(TONDepositAttachmentNano)) {
				t.Fatal("no smaller integer advance within baseline", candidate)
			}
			m, quoted := probe(uint32(candidate.IntPart()), true)
			if token != nil {
				checkLiveGrossJettonRecheck(t, ctx, node, n, ep, payer, platform, token, m, pay, at, quoted)
			}
		})
	}
}

// Replay the exact placeholder message on a later head. These in-memory fee
// terms exercise the broadcast decision without issuing an order or signatures.
func checkLiveGrossJettonRecheck(t *testing.T, ctx context.Context, node *Service, n Network, ep Endpoint, payer, platform tonW5Account, token *tonDepositJetton, m tonDepositMessage, pay decimal.Decimal, at time.Time, quoted tonDepositBudget) {
	t.Helper()
	rent, err := node.tonStorageAllowance(ctx, n, ep, payer, at, token)
	if err != nil {
		t.Fatal(err)
	}
	q := DepositPreview{
		AssetID: TONDepositTestUSDT, GrossUSD: "0.02", TON: &TONDepositTerms{SeparatePlatformStorage: true},
		MaxGas:                 quoted.network.Sub(quoted.platformStorage).Add(rent.total).String(),
		RelayAttached:          decimal.New(int64(m.w5AdvanceNano)+tonJettonActionNano, -9).String(),
		EstimatedSenderPaidGas: quoted.senderPaid.String(),
	}
	if err = quoted.checkBroadcastBudget(q, platform.balance); err != nil {
		t.Fatal(err)
	}
	// Storage can accrue after an accepted quote and before its W5 signature expires.
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-time.After(time.Until(at.Add(time.Minute))):
	}
	head, err := node.tonDepositHead(ctx, n, ep, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if !head.After(at.Add(depositPreviewTTL)) || head.Unix() >= int64(m.queryID) {
		t.Fatal("expected a later head within the original authorization window", head)
	}
	repeated, err := node.emulateTONDeposit(ctx, n, ep, m)
	if err != nil {
		t.Fatal(err)
	}
	replayedRoot, err := repeated.readTransaction(1)
	if err != nil {
		t.Fatal(err)
	}
	stale := time.Unix(int64(replayedRoot.Now), 0).Sub(head).Abs() >= depositPreviewTTL
	if _, err = repeated.budget(m, payer, platform, token, pay, head, true); (err == nil) == stale {
		t.Fatalf("unexpected replay result for head %d, trace %d: %v", head.Unix(), replayedRoot.Now, err)
	}
	fresh, err := buildTONPreflightMessage(payer, platform, token, pay.Shift(tonJettonDecimals).BigInt(), uint32(m.queryID), m.w5AdvanceNano, head, "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fresh.platformPayload.Hash(), m.platformPayload.Hash()) || bytes.Equal(fresh.external.Hash(), m.external.Hash()) {
		t.Fatal("expected the original platform payload in a distinct simulation envelope")
	}
	trace, err := node.emulateTONDeposit(ctx, n, ep, fresh)
	if err != nil {
		t.Fatal(err)
	}
	current, err := trace.budget(fresh, payer, platform, token, pay, head, true)
	if err != nil {
		t.Fatal(err)
	}
	root, err := trace.readTransaction(1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("originalEnvelope=%x preflightEnvelope=%x samePayload=%x replayTime=%d freshTime=%d staleReplay=%t", m.external.Hash(), fresh.external.Hash(), fresh.platformPayload.Hash(), replayedRoot.Now, root.Now, stale)
	err = current.checkBroadcastBudget(q, platform.balance)
	var conflict *apperror.Error
	if current.senderPaid.Equal(quoted.senderPaid) {
		if err != nil {
			t.Fatal(err)
		}
	} else if !errors.As(err, &conflict) || conflict.Code != apperror.Conflict {
		t.Fatalf("changed wallet fee did not stop relay with a fee conflict: %v", err)
	}
	t.Logf("head=%d recheck=%d message=%x networkCap=%s eligibleCost=%s advanceNano=%d w5Cost=%s walletQuoted=%s walletRechecked=%s allowed=%t", at.Unix(), head.Unix(), m.external.Hash(), q.MaxGas, current.network.Sub(current.platformStorage), m.w5AdvanceNano, current.execution, quoted.senderPaid, current.senderPaid, err == nil)
}

func TestLiveTONDepositSizedQuote(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_DEPOSIT_ADVANCE") != "1" {
		t.Skip("explicit read-only TON Testnet emulation required")
	}
	const api = "https://testnet.tonapi.io"
	now := time.Now().Unix()
	route := &TONDepositFeeConfig{PlatformWallet: tonDepositPlatform, TonAPIURL: api}
	s, err := New(Config{
		Timeout:  30 * time.Second,
		Networks: []Endpoint{{Network: TONTestnet, URL: api, TestUSDTContract: TONDepositTestMaster}},
		DepositQuotes: &DepositQuoteConfig{
			Version: "sized-test", AsOf: now - 1, ValidUntil: now + 600,
			Assets:    []DepositQuoteRate{{TONTestnetNative, "2", "0.001"}, {TONDepositTestUSDT, "0.98", "0.004"}},
			TONNative: route, TONTestUSDT: route, TONNativeExecution: true, TONTestUSDTExecution: true,
			TONNativeBeneficiary: true, TONTestUSDTBeneficiary: true,
		},
	}, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.publicTonAPI.SetLimit(rate.Every(2 * time.Second))
	for _, tc := range []struct {
		name, id    string
		beneficiary bool
	}{
		{"self-ton", TONTestnetNative, false}, {"other-ton", TONTestnetNative, true},
		{"self-jetton", TONDepositTestUSDT, false}, {"other-jetton", TONDepositTestUSDT, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			var q DepositPreview
			var err error
			if tc.beneficiary {
				q, err = s.PreviewBeneficiaryDeposit(ctx, 1, DepositBeneficiary{UserID: 2, Idx: "test-beneficiary"}, tc.id, "0.02", tonDepositUser)
			} else {
				q, err = s.PreviewWalletDeposit(ctx, 1, tc.id, "0.02", tonDepositUser)
			}
			if err != nil {
				t.Fatal(err)
			}
			attached, err := decimal.NewFromString(q.RelayAttached)
			if err != nil {
				t.Fatal(err)
			}
			surplus, err := decimal.NewFromString(q.RelaySurplus)
			if err != nil {
				t.Fatal(err)
			}
			w5 := attached
			if tc.id == TONDepositTestUSDT {
				w5 = w5.Sub(decimal.New(tonJettonActionNano, -9))
			}
			if !w5.IsPositive() || !w5.LessThan(decimal.New(TONDepositAttachmentNano, -9)) || surplus.IsNegative() || !surplus.LessThan(w5) ||
				q.TONFailureFeeCapUSD != decimal.RequireFromString(q.GasUSD).Truncate(2).StringFixed(2) || !q.FeeFundingPending || q.QuoteIdx != "" || q.TON == nil || len(q.EmulatedMessageHash) != 64 || q.ExpiresAt <= time.Now().UnixMilli() {
				t.Fatal("unexpected sized wallet preview", q)
			}
			if tc.beneficiary && (q.Beneficiary == nil || q.GrossUSD != "0.02") {
				t.Fatal("missing beneficiary gross terms", q)
			}
			if !tc.beneficiary {
				quantity := decimal.RequireFromString(q.PayQuantity)
				rate := decimal.RequireFromString(q.USDPerCoin)
				recoverableUSD := decimal.RequireFromString(q.GasUSD)
				if tc.id == TONDepositTestUSDT {
					walletPaid := decimal.RequireFromString(q.EstimatedSenderPaidGas)
					recoverableUSD = recoverableUSD.Sub(walletPaid.Mul(decimal.RequireFromString(q.GasUSDPerCoin)))
				}
				net := quantity.Mul(rate).Sub(recoverableUSD)
				target := decimal.RequireFromString(q.TargetUSD)
				oneAtomUSD := rate.Shift(-int32(q.PayDecimals))
				if net.LessThan(target) || !net.Sub(oneAtomUSD).LessThan(target) || net.Truncate(2).StringFixed(2) != q.NetUSD {
					t.Fatal("payment is not the minimum quantity for the quoted net credit", q, net)
				}
			}
			t.Logf("pay=%s attachedTON=%s w5TON=%s surplusTON=%s networkTON=%s senderPaidTON=%s netUSD=%s simulation=%s", q.PayQuantity, attached, w5, surplus, q.EstimatedGas, q.EstimatedSenderPaidGas, q.NetUSD, q.EmulatedMessageHash)
		})
	}
}
