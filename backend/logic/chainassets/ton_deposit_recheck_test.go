package chainassets

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/address"
)

// The W5 has sufficient funds for every case. Only the split of the fixed
// gross amount changes, even though the overall network cost remains in budget.
func TestTONDepositBroadcastSenderFee(t *testing.T) {
	b := tonDepositBudget{network: decimal.New(3553306, -9), platformStorage: decimal.New(3281, -9), senderPaid: decimal.New(3235, -9), dispatch: decimal.New(500000, -9)}
	balance := decimal.NewFromInt(1)
	for _, tc := range []struct {
		name, asset, gross, quoted string
		conflict                   bool
	}{
		{"exact split", TONDepositTestUSDT, "0.02", "0.000003235", false},
		{"payer would spend more", TONDepositTestUSDT, "0.02", "0.000003234", true},
		{"payer would spend less", TONDepositTestUSDT, "0.02", "0.000003236", true},
		{"missing gross split", TONDepositTestUSDT, "0.02", "", true},
		{"older net quote", TONDepositTestUSDT, "", "", false},
		{"native gross quote", TONTestnetNative, "0.02", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := DepositPreview{AssetID: tc.asset, GrossUSD: tc.gross, EstimatedSenderPaidGas: tc.quoted, RelayAttached: "0.053", MaxGas: "0.003550025", TON: &TONDepositTerms{SeparatePlatformStorage: true}}
			err := b.checkBroadcastBudget(q, balance)
			var conflict *apperror.Error
			if tc.conflict {
				if !errors.As(err, &conflict) || conflict.Code != apperror.Conflict {
					t.Fatal("expected fee conflict", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTONPreflightPreservesArchivedPayment(t *testing.T) {
	for _, name := range []string{"ton-self-deposit-credit", "ton-jetton-beneficiary-deposit"} {
		t.Run(name, func(t *testing.T) {
			f := loadTONAuditSample(t, name)
			q := f.Quote
			relay, err := q.BindTONDeposit(f.UserSignature, f.OrderSignature)
			if err != nil {
				t.Fatal(err)
			}
			user, err := tonQuotedWallet(q.WalletAddress, q.TON.UserKey, q.TON.UserSeqno)
			if err != nil {
				t.Fatal(err)
			}
			platform := relay.platform
			var token *tonDepositJetton
			if j := relay.Jetton; j != nil {
				token = &tonDepositJetton{sender: address.MustParseRawAddr(j.SenderWallet), receiver: address.MustParseRawAddr(j.ReceiverWallet)}
			}
			quote, err := buildTONDepositMessage(user, platform, token, relay.Atoms, q.TON.ValidUntil, TONDepositAttachmentNano)
			if err != nil || hex.EncodeToString(quote.external.Hash()) != q.EmulatedMessageHash {
				t.Fatal("archived quote message", err)
			}
			last := quote.external.Hash()
			for _, seconds := range []int64{0, 60} {
				head := time.UnixMilli(q.QuotedAt).Add(time.Duration(seconds) * time.Second)
				m, err := buildTONPreflightMessage(user, platform, token, relay.Atoms, q.TON.ValidUntil, TONDepositAttachmentNano, head, "")
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(m.platformPayload.Hash(), quote.platformPayload.Hash()) ||
					!bytes.Equal(m.authorization.Hash(), quote.authorization.Hash()) || bytes.Equal(m.external.Hash(), last) {
					t.Fatal("preflight changed payment terms or reused the envelope")
				}
				body := m.dispatch.BeginParse()
				body.MustLoadSlice(body.BitsLeft() - ed25519.SignatureSize*8)
				if ed25519.Verify(platform.key, m.platformPayload.Hash(), body.MustLoadSlice(ed25519.SignatureSize*8)) {
					t.Fatal("emulator received a spendable platform signature")
				}
				last = m.external.Hash()
			}
		})
	}
}

func TestTONRelayBindsSizedAdvance(t *testing.T) {
	for _, name := range []string{"ton-self-deposit-credit", "ton-jetton-beneficiary-deposit"} {
		t.Run(name, func(t *testing.T) {
			f := loadTONAuditSample(t, name)
			q := f.Quote
			old, err := q.BindTONDeposit(f.UserSignature, f.OrderSignature)
			if err != nil {
				t.Fatal(err)
			}
			user, err := tonQuotedWallet(q.WalletAddress, q.TON.UserKey, q.TON.UserSeqno)
			if err != nil {
				t.Fatal(err)
			}
			var token *tonDepositJetton
			const advance = 491207
			attached := int64(advance)
			if j := old.Jetton; j != nil {
				token = &tonDepositJetton{sender: address.MustParseRawAddr(j.SenderWallet), receiver: address.MustParseRawAddr(j.ReceiverWallet)}
				attached += tonJettonActionNano
			}
			q.RelayAttached = decimal.New(attached, -9).String()
			if _, err := q.TONRelay(nil, nil); err == nil {
				t.Fatal("resized a previously emulated relay")
			}
			m, err := buildTONDepositMessage(user, old.platform, token, old.Atoms, q.TON.ValidUntil, advance)
			if err != nil {
				t.Fatal(err)
			}
			q.EmulatedMessageHash = hex.EncodeToString(m.external.Hash())
			r, err := q.TONRelay(nil, nil)
			if err != nil || r.W5AdvanceNano != advance || r.RelayAttachedNano != attached || !bytes.Equal(r.Wire, m.external.ToBOC()) {
				t.Fatal("did not reproduce sized relay", err)
			}
			u, _ := hex.DecodeString(f.UserSignature)
			ps, _ := hex.DecodeString(f.PlatformSignature)
			if _, err := q.TONRelay(u, ps); err == nil {
				t.Fatal("accepted the platform signature for a different advance")
			}
			for _, bad := range []string{"0", "0.003000001", "0.0000000001"} {
				v := decimal.RequireFromString(bad)
				if token != nil {
					v = v.Add(decimal.New(tonJettonActionNano, -9))
				}
				q.RelayAttached = v.String()
				if _, err := q.tonW5Advance(); err == nil {
					t.Fatal("accepted invalid W5 advance", q.RelayAttached)
				}
			}
		})
	}
}

func TestTONDepositRequotesOutsideW5Allowance(t *testing.T) {
	q := DepositPreview{AssetID: TONTestnetNative, TON: &TONDepositTerms{SeparatePlatformStorage: true}, TONFailureFeeCapUSD: "0.00",
		RelayAttached: "0.000442244", RelaySurplus: "0.000000014", MaxGas: "0.001183115"}
	for _, tc := range []struct {
		costNano int64
		requote  bool
	}{
		{442230, false}, {442244, false}, {442245, true}, {442229, true},
	} {
		b := tonDepositBudget{network: decimal.New(1183100, -9), execution: decimal.New(tc.costNano, -9)}
		err := b.checkBroadcastBudget(q, decimal.NewFromInt(1))
		var conflict *apperror.Error
		if tc.requote != (err != nil) || (err != nil && (!errors.As(err, &conflict) || conflict.Code != apperror.Conflict)) {
			t.Fatalf("W5 cost %d, expected requote %v: %v", tc.costNano, tc.requote, err)
		}
	}
}
