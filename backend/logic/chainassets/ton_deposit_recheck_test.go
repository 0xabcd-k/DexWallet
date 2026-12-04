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
				m, err := buildTONPreflightMessage(user, platform, token, relay.Atoms, q.TON.ValidUntil, TONDepositAttachmentNano, head)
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
