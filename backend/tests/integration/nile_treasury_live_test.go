//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/ethereum/go-ethereum/crypto"
)

// One explicit action, exclusive evidence file and dedicated test wallets.
func TestNileTreasuryLive(t *testing.T) {
	action := os.Getenv("DEXWALLET_TEST_NILE_MOVE")
	if action == "" {
		t.Skip("explicit Nile transfer required")
	}
	source, target, role := nileWithdrawalSender, nileWithdrawalRecipient, bo.WalletSettlement
	asset, qty, limit := chainassets.TRONNileTRX, "3", int64(500000)
	symbol, kind, _ := strings.Cut(action, "_")
	if symbol == "usdt" {
		asset, qty, limit = chainassets.NileWithdrawalUSDT, "0.001", 4000000
	} else if symbol != "trx" {
		t.Fatal("unknown asset")
	}
	path := os.Getenv("DEXWALLET_TEST_NILE_MOVE_KEYS")
	if kind == bo.MoveSweep {
		source, target, role = target, source, bo.WalletCollection
		path = os.Getenv("DEXWALLET_TEST_NILE_MOVE_COLLECTOR")
		if symbol == "trx" {
			qty = "0.1"
		}
	} else if kind != bo.MoveRebalance {
		t.Fatal("unknown purpose")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var keys struct {
		PrivateKey string
		Sponsor    struct{ PrivateKey string }
	}
	if json.Unmarshal(raw, &keys) != nil {
		t.Fatal("invalid test fixture")
	}
	encoded := keys.Sponsor.PrivateKey
	if kind == bo.MoveSweep {
		encoded = keys.PrivateKey
	}
	key, err := crypto.HexToECDSA(strings.TrimPrefix(encoded, "0x"))
	if err != nil {
		t.Fatal("invalid test key")
	}
	defer key.D.SetInt64(0)
	chain := nileSettlementPrices(t, "https://nile.trongrid.io", "0.3", "1")
	name := "nt_" + action
	root, db, _, s, _ := settlementTreasuryFixture(t, name, false, nileWithdrawalSender, asset)
	ctx, cancel := context.WithTimeout(root, 5*time.Minute)
	defer cancel()
	wallets := []bo.TreasuryAddress{{Address: source, Role: role}, {Address: target, Role: bo.WalletWithdrawal}}
	req := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: kind, Sender: source, Recipient: target, AssetID: asset, Quantity: qty, Reason: "isolated Nile transfer verification"}
	_, idx, reviewed := approvedMove(t, ctx, name, db, s, chain, req, wallets)
	exec := s.NileMoves()
	r, err := exec.Sign(ctx, chain, wallets, idx, key, limit)
	if err != nil {
		t.Fatal("sign", err)
	}
	hash := r.PayoutSignature
	marker, err := os.OpenFile(os.Getenv("DEXWALLET_TEST_NILE_MOVE_TXID_FILE"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = marker.WriteString(hash + "\n")
	if err = errors.Join(err, marker.Sync(), marker.Close()); err != nil {
		t.Fatal(err)
	}
	t.Logf("Nile %s original=%s estimated=%d budget=%d", action, hash, reviewed.EstimatedFeeSun, reviewed.FeeCapSun)
	for i := 0; ; i++ {
		r, err = exec.Advance(ctx, chain, idx, hash)
		if err == nil && r.State != bo.MoveSending {
			break
		}
		if i == 0 || i%12 == 0 {
			t.Logf("observing %s state=%s %v", hash, r.State, err)
		}
		if ctx.Err() != nil || errors.Is(err, chainsend.ErrConflict) {
			t.Fatal("original transaction", hash, r.State, err)
		}
		time.Sleep(4 * time.Second)
	}
	replay, err := exec.Advance(ctx, chain, idx, hash)
	if err != nil || r.State != bo.MoveDelivered || replay != r || !r.ActualFeeSun.Valid || ledgerCount(t, db, "tron_payout") != 1 || ledgerCount(t, db, "chain_transfer_event") != 1 {
		t.Fatal("recovery", err)
	}
	var block int64
	if err = db.QueryRow("SELECT slot FROM chain_observed_transaction WHERE signature=?", hash).Scan(&block); err != nil {
		t.Fatal(err)
	}
	t.Logf("Nile %s delivered block=%d atoms=%s fee=%d", action, block, r.AmountAtoms, r.ActualFeeSun.Int64)
}
