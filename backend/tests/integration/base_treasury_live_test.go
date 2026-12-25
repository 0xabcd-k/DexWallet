//go:build integration

package integration

import (
	"context"
	"errors"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/ethereum/go-ethereum/crypto"
)

// Opt in to one specific transaction and source nonce. Run each direction
// in a separate role configuration with two dedicated project test wallets.
func TestBaseTreasurySepoliaLive(t *testing.T) {
	action := os.Getenv("DEXWALLET_TEST_BASE_MOVE")
	if action == "" {
		t.Skip("one explicit Sepolia transfer required")
	}
	const collector = "0xeda9fc7987a390a8b266c3dcc4d05718b6c50f44"
	expected, err := strconv.ParseUint(os.Getenv("DEXWALLET_TEST_BASE_MOVE_NONCE"), 10, 64)
	if err != nil {
		t.Fatal("explicit source nonce required")
	}
	chain, _, sponsor := surplusSepolia(t)
	second, err := crypto.LoadECDSA(os.Getenv("DEXWALLET_TEST_BASE_MOVE_KEY_FILE"))
	if err != nil || !strings.EqualFold(crypto.PubkeyToAddress(second.PublicKey).Hex(), collector) {
		t.Fatal("dedicated Base collector required")
	}
	source, target, key, role := settlementBaseTreasury, collector, sponsor, bo.WalletSettlement
	asset, qty := chainassets.BaseSepoliaETH, "0.00001"
	symbol, kind, _ := strings.Cut(action, "_")
	if symbol == "usdc" {
		asset, qty = baseusdc.AssetID, "0.001"
	} else if symbol != "eth" {
		t.Fatal("unknown test asset")
	}
	if kind == bo.MoveSweep {
		source, target, key, role = collector, settlementBaseTreasury, second, bo.WalletCollection
		if symbol == "eth" {
			qty = "0.000001"
		}
	} else if kind != bo.MoveRebalance {
		t.Fatal("unknown test purpose")
	}
	name := "bt_" + action
	root, db, _, s, _ := settlementTreasuryFixture(t, name, false, settlementBaseTreasury, asset)
	ctx, cancel := context.WithTimeout(root, 42*time.Minute)
	defer cancel()
	wallets := []bo.TreasuryAddress{{Address: source, Role: role}, {Address: target, Role: bo.WalletWithdrawal}}
	req := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: kind, Sender: source, Recipient: target, AssetID: asset, Quantity: qty, Reason: "isolated Sepolia transfer verification"}
	nonce, err := chain.PendingBaseNonce(ctx, source)
	if err != nil || nonce != expected {
		t.Fatal("check original nonce", nonce, expected, err)
	}
	_, idx, reviewed := approvedMove(t, ctx, name, db, s, chain, req, wallets)
	exec := s.BaseMoves()
	r, err := exec.Sign(ctx, chain, wallets, idx, key, big.NewInt(baseSurplusLimit))
	if err != nil {
		t.Fatal("sign", err)
	}
	hash := r.PayoutSignature
	var signedNonce uint64
	if err = db.QueryRow("SELECT nonce FROM base_payout WHERE tx_hash=?", hash).Scan(&signedNonce); err != nil || signedNonce != expected {
		t.Fatal("wrong nonce", err)
	}
	t.Logf("Sepolia %s original=%s nonce=%d budget=%s", action, hash, signedNonce, reviewed.FeeWei)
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
		time.Sleep(20 * time.Second)
	}
	replay, err := exec.Advance(ctx, chain, idx, hash)
	if err != nil || r.State != bo.MoveDelivered || replay != r || r.ActualFeeWei == "" || ledgerCount(t, db, "base_payout") != 1 || ledgerCount(t, db, "chain_transfer_event") != 1 {
		t.Fatal("recovery", err)
	}
	var block int64
	if err = db.QueryRow("SELECT slot FROM chain_observed_transaction WHERE signature=?", hash).Scan(&block); err != nil {
		t.Fatal(err)
	}
	t.Logf("Sepolia %s delivered block=%d atoms=%s fee=%s", action, block, r.AmountAtoms, r.ActualFeeWei)
}
