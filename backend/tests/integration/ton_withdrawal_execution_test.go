//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/sendprobe"
	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// A retained, exclusively locked database identifies the original order on every invocation.
func TestTONWithdrawalTestnetRoundTrip(t *testing.T) {
	tonWithdrawalRoundTrip(t, false)
}
func TestTONUSDTWithdrawalTestnetRoundTrip(t *testing.T) { tonWithdrawalRoundTrip(t, true) }

func tonWithdrawalRoundTrip(t *testing.T, jetton bool) {
	stateEnv, label := "DEXWALLET_TEST_TON_WITHDRAWAL_STATE", "wd_ton_native"
	if jetton {
		stateEnv, label = "DEXWALLET_TEST_TON_USDT_WITHDRAWAL_STATE", "wd_ton_jetton"
	}
	state := os.Getenv(stateEnv)
	if state == "" {
		t.Skip("explicit TON Testnet payout")
	}
	const sender = "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212"
	recipient := "0:0a8aa130219132959f7fe5096918597273462b12d12a2c51175844263b285e53"
	receiverKey := "ad717fcbf82906341200620945abcec7bfb2bb60a3b3da5f2990b5344a680fbe"
	total, asset, rule, net, cap := "0.11", chainassets.TONTestnetNative, wd.TONNativeFeeRule, "10000000", "1000000"
	master := ""
	var jettonBudget int64
	rates := []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "10", EstimatedGas: "0"}}
	if jetton {
		total, asset, rule, net, cap = "0.07", chainassets.TONDepositTestUSDT, wd.TONUSDTSuccessRule, "20000", "5000000"
		master, jettonBudget = chainassets.TONDepositTestMaster, 5000000
		key, e := withdrawalprobe.ReadTONTestKey(os.Getenv("DEXWALLET_TEST_TON_USDT_RECEIVER_KEY_FILE"))
		if e != nil {
			t.Fatal(e)
		}
		pub := key.Public().(ed25519.PublicKey)
		clear(key)
		dest, e := wallet.AddressFromPubKey(pub, wallet.ConfigV5R1Final{NetworkGlobalID: -3}, 0)
		if e != nil {
			t.Fatal(e)
		}
		recipient, receiverKey = dest.StringRaw(), hex.EncodeToString(pub)
		rates = append(rates, chainassets.DepositQuoteRate{AssetID: asset, USDPerCoin: "1", EstimatedGas: "0"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	db, err := sendprobe.OpenSendDatabase(state, label, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, TestUSDTContract: master, URL: "https://testnet.toncenter.com", APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "ton-withdrawal-roundtrip", AsOf: now - 5, ValidUntil: now + 600, Assets: rates}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	cfg := &wd.Config{EnableTON: !jetton, EnableTONUSDT: jetton, TONPreview: &chainassets.TONWithdrawalConfig{Treasury: sender, TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000, JettonFeeBudgetNano: jettonBudget}, MinUSD: total, MaxUSD: total, Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	s, tx := fundedWithdrawalService(t, db.DB, chain, cfg)
	id := originalWithdrawalRequest(t, db.DB, s, wd.QuoteRequest{AssetID: asset, Recipient: recipient, PublicKey: receiverKey, TotalUSD: total}, rule)
	pub, _ := hex.DecodeString("6830aa3256b0c18ebec2dba8770d35543b291feed73902dfd933465e6ad267e2")
	rcfg := chainsend.RecoveryDefaults()
	rcfg.PublicKey = base64.StdEncoding.EncodeToString(pub)
	rcfg.JettonMaster = master
	rcfg.SubwalletID = 698983191
	rcfg.RetryInterval = 5 * time.Second
	w, err := rcfg.Wallet()
	if err != nil {
		t.Fatal(err)
	}
	conn := sqlx.NewSqlConnFromDB(db.DB)
	store := chainsend.NewStore(conn, tx)
	out, err := chainsend.NewTON(store, w, nil, chain)
	if err != nil {
		t.Fatal(err)
	}
	receipts := chainreceipt.NewTON(conn, tx, chain)
	out.WithWithdrawalSettlement(s.SettleTON, s.FailTON)
	out.WithJettonWithdrawalSettlement(s.SettleTONUSDT)
	authorize := s.AuthorizeTON
	if jetton {
		authorize = s.AuthorizeTONUSDT
	}
	r, err := s.Detail(ctx, 1, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Sender != sender || r.NetAtoms.String() != net || r.FeeAtoms.String() != cap || r.TonPublicKey != receiverKey {
		t.Fatal("unexpected original TON payout terms")
	}
	if r.Status == wd.Ready {
		key, e := withdrawalprobe.ReadTONTestKey(os.Getenv("DEXWALLET_TEST_TON_WITHDRAWAL_KEY_FILE"))
		if e != nil {
			t.Fatal(e)
		}
		r, err = authorize(ctx, id, recipient, total, key, out)
		clear(key)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !r.TonIntentId.Valid || r.TxSignature == "" {
		t.Fatal("missing bound signature", r.Status)
	}
	t.Logf("original order=%d intent=%d signedBody=%s", id, r.TonIntentId.Int64, r.TxSignature)
	again, err := authorize(ctx, id, recipient, total, nil, out)
	if err != nil || again.TxSignature != r.TxSignature {
		t.Fatal("duplicate authorization", err)
	}
	recovery, err := chainsend.NewRecovery(db.DB, out, receipts, rcfg)
	if err != nil {
		t.Fatal(err)
	}
	for r.Status == wd.Executing {
		_, e := recovery.RunOne(ctx)
		if e != nil && !errors.Is(e, chainreceipt.ErrUnconfirmed) {
			t.Log("observe", e)
			if errors.Is(e, chainsend.ErrExpired) || errors.Is(e, chainreceipt.ErrInvalidEvidence) || errors.Is(e, chainsend.ErrConflict) {
				t.Fatal(e)
			}
		}
		r, err = s.Detail(ctx, 1, id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status == wd.Executing {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(6 * time.Second):
			}
		}
	}
	if r.Status != wd.Completed {
		t.Fatal(r.Status)
	}
	before, err := store.Find(ctx, chainsend.TONWithdrawalKey(id))
	if err != nil {
		t.Fatal(err)
	}
	hash, err := out.Step(ctx, chainsend.TONWithdrawalKey(id), receipts)
	if err != nil || hash != r.TonReceiptHash {
		t.Fatal("repeat recovery", err)
	}
	var debit decimal.Decimal
	if jetton {
		if !r.TonJettonEvidence.Valid || !r.TonActualFundingNano.Valid || !r.ActualFeeAtoms.Valid {
			t.Fatal("missing Jetton settlement evidence")
		}
		sum := r.ActualFeeAtoms.Decimal.Add(r.TonActualFundingNano.Decimal)
		debit = r.NetAtoms.Shift(-6).Mul(r.UsdPerCoin).Add(decimal.Min(sum, r.FeeAtoms).Shift(-9).Mul(r.GasUsdPerCoin.Decimal)).Truncate(2)
		t.Logf("Jetton credit tx=%s atoms=%s networkNano=%s fundingNano=%s", hash, r.NetAtoms, r.ActualFeeAtoms.Decimal, r.TonActualFundingNano.Decimal)
	} else {
		cost, err := out.NativeWithdrawalCost(ctx, chainsend.TONWithdrawalKey(id), hash, receipts)
		if err != nil {
			t.Fatal(err)
		}
		if r.ActualFeeAtoms.Decimal.String() != cost.ChargeableNano || r.TonActualRecipientFeeNano.Decimal.String() != cost.RecipientFeeNano || r.NetAtoms.Sub(r.TonActualRecipientFeeNano.Decimal).String() != cost.RecipientGainNano {
			t.Fatal("settlement differs from archived proof")
		}
		debit = r.NetAtoms.Add(decimal.Min(r.ActualFeeAtoms.Decimal, r.FeeAtoms)).Shift(-9).Mul(r.UsdPerCoin).Truncate(2)
		t.Logf("senderTx=%s recipientTx=%s deliveredNano=%s recipientFeeNano=%s recipientGainNano=%s platformFeeNano=%s storageNano=%s chargeableNano=%s", cost.SenderTx, hash, cost.SentNano, cost.RecipientFeeNano, cost.RecipientGainNano, cost.PlatformFeeNano, cost.StorageNano, cost.ChargeableNano)
	}
	var available, held decimal.Decimal
	if err = db.DB.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil {
		t.Fatal(err)
	}
	var vouchers int
	if err = db.DB.QueryRow("SELECT COUNT(*) FROM ledger_voucher WHERE business_type='withdrawal' AND business_id=? AND action='consume'", id).Scan(&vouchers); err != nil {
		t.Fatal(err)
	}
	sent, err := store.Find(ctx, chainsend.TONWithdrawalKey(id))
	if err != nil {
		t.Fatal(err)
	}
	if sent.Attempts < 1 || sent.Attempts != before.Attempts || sent.BodyHash != again.TxSignature || vouchers != 1 || !held.IsZero() || !available.Equal(decimal.NewFromInt(5).Sub(debit)) {
		t.Fatal(sent.Attempts, vouchers, available, held)
	}
	t.Logf("chargedUSD=%s returnedUSD=%s heldUSD=%s broadcastAttempts=%d consumeVouchers=%d", debit, r.TotalUsd.Sub(debit), held, sent.Attempts, vouchers)
}
