//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
)

// Run one reviewed transfer between two dedicated Testnet V4R2 wallets.
// Each direction has an isolated database and role configuration.
func TestTONTreasuryLive(t *testing.T) {
	action := os.Getenv("DEXWALLET_TEST_TON_MOVE")
	if action == "" {
		t.Skip("explicit TON Testnet move required")
	}
	const treasury = "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212"
	const collector = "0:ac6394fb23bd01278f50055c0f6d9324adfe61e8a133597667d50087aee5f906"
	from, to, role := treasury, collector, bo.WalletSettlement
	asset, qty, limit := chainassets.TONTestnetNative, "0.046", int64(1000000)
	symbol, purpose, _ := strings.Cut(action, "_")
	if symbol == "usdt" {
		asset, qty, limit = chainassets.TONDepositTestUSDT, "0.001", 5000000
	} else if symbol != "ton" {
		t.Fatal("unknown TON asset")
	}
	if purpose == bo.MoveSweep {
		from, to, role = collector, treasury, bo.WalletCollection
		if symbol == "ton" {
			qty = "0.045"
		}
	} else if purpose != bo.MoveRebalance {
		t.Fatal("unknown transfer purpose")
	}
	key, err := withdrawalprobe.ReadTONTestKey(os.Getenv("DEXWALLET_TEST_TON_MOVE_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	name := "tm_" + action
	root, db, _, s, _ := settlementTreasuryFixture(t, name, false, treasury, asset)
	ctx, cancel := context.WithTimeout(root, 6*time.Minute)
	defer cancel()
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: "https://testnet.toncenter.com", TestUSDTContract: chainassets.TONDepositTestMaster, APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	wallets := []bo.TreasuryAddress{{Address: from, Role: role}, {Address: to, Role: bo.WalletWithdrawal}}
	req := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: purpose, Sender: from, Recipient: to, AssetID: asset, Quantity: qty, Reason: "isolated TON Testnet transfer verification"}
	_, idx, reviewed := approvedMove(t, ctx, name, db, s, chain, req, wallets)
	exec := s.TONMoves()
	r, err := exec.Sign(ctx, chain, wallets, idx, key, limit)
	if err != nil {
		t.Fatal("sign", err)
	}
	hash := r.PayoutSignature
	marker, err := os.OpenFile(os.Getenv("DEXWALLET_TEST_TON_MOVE_HASH_FILE"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = marker.WriteString(hash + "\n")
	if err = errors.Join(err, marker.Sync(), marker.Close()); err != nil {
		t.Fatal(err)
	}
	t.Logf("Testnet %s body=%s budget=%d estimate=%d funding=%d gain=%d", action, hash, reviewed.FeeCapNano, reviewed.EstimatedFeeNano, reviewed.EstimatedFundingNano, reviewed.EstimatedGainNano)
	for i := 0; ; i++ {
		r, err = exec.Advance(ctx, chain, idx, hash)
		if err == nil && r.State != bo.MoveSending {
			break
		}
		if i%5 == 0 {
			t.Logf("observing %s state=%s %v", hash, r.State, err)
		}
		if ctx.Err() != nil || errors.Is(err, chainsend.ErrConflict) {
			t.Fatal("original TON", hash, r.State, err)
		}
		time.Sleep(5 * time.Second)
	}
	replay, err := exec.Advance(ctx, chain, idx, hash)
	if err != nil || r.State != bo.MoveDelivered || replay != r || !r.ActualFeeNano.Valid || ledgerCount(t, db, "chain_send_intent") != 1 || ledgerCount(t, db, "chain_transfer_event") != 1 {
		t.Fatal("recovery", r.State, err)
	}
	var receipt string
	var attempts int
	if err = db.QueryRow("SELECT attempts,recovery_receipt_hash FROM chain_send_intent WHERE body_hash=? AND recovery_state='confirmed'", hash).Scan(&attempts, &receipt); err != nil || attempts != 1 || len(receipt) != 64 {
		t.Fatal("attempts", attempts, err)
	}
	t.Logf("Testnet %s receipt=%s atoms=%s gain=%d fee=%d funding=%d storage=%d", action, receipt, r.AmountAtoms, r.ActualGainNano, r.ActualFeeNano.Int64, r.FundedNano, r.StorageNano)
}
