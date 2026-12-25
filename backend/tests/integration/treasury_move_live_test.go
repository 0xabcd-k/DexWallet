//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/mr-tron/base58"
)

// Explicit opt-in only. Each subtest spends Devnet funds between two
// dedicated project wallets, never a customer wallet or mainnet address.
func TestDevnetTreasuryMovesLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TREASURY_DEVNET") != "1" {
		t.Skip("requires explicit Devnet transfer")
	}
	const collector = "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_TREASURY_KEYS"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var keys struct{ Sponsor, Recipient ed25519.PrivateKey }
	if json.Unmarshal(raw, &keys) != nil {
		t.Fatal("dedicated project wallet file required")
	}
	defer clear(keys.Sponsor)
	defer clear(keys.Recipient)
	for addr, key := range map[string]ed25519.PrivateKey{settlementTreasury: keys.Sponsor, collector: keys.Recipient} {
		if len(key) != ed25519.PrivateKeySize || base58.Encode(key.Public().(ed25519.PublicKey)) != addr {
			t.Fatal("wrong Devnet treasury fixture")
		}
	}
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: "https://api.devnet.solana.com", TestUSDTContract: liveTestUSDTMint}}, Timeout: 20 * time.Second}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	for _, asset := range []struct{ label, id, quantity string }{
		{"sol", chainassets.SolanaDevnetSOL, "0.0001"}, {"usdc", chainassets.SolanaDevnetUSDC, "0.001"}, {"usdt", merchantTestUSDT, "0.001"},
	} {
		for _, purpose := range []string{bo.MoveSweep, bo.MoveRebalance} {
			label := asset.label + "_" + purpose
			t.Run(label, func(t *testing.T) {
				name := "live_" + label
				sender, target, key, role := collector, settlementTreasury, keys.Recipient, bo.WalletCollection
				if purpose == bo.MoveRebalance {
					sender, target, key, role = settlementTreasury, collector, keys.Sponsor, bo.WalletSettlement
				}
				root, db, _, s, _ := settlementTreasuryFixture(t, name, false, settlementTreasury, asset.id)
				ctx, cancel := context.WithTimeout(root, 3*time.Minute)
				defer cancel()
				wallets := []bo.TreasuryAddress{{Address: sender, Role: role}, {Address: target, Role: bo.WalletWithdrawal}}
				req := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: purpose, Sender: sender, Recipient: target, AssetID: asset.id, Quantity: asset.quantity, Reason: "isolated Devnet transfer verification"}
				_, idx, r := approvedMove(t, ctx, name, db, s, chain, req, wallets)
				if r.FeeLamports != 5000 || r.FundingLamports != 0 {
					t.Fatal("unexpected fee or reserve", r.FeeLamports, r.FundingLamports)
				}
				exec := s.SolMoves()
				r, e := exec.Sign(ctx, chain, wallets, idx, key, 5000, 0)
				if e != nil {
					t.Fatal("sign", e)
				}
				sig := r.PayoutSignature
				t.Logf("Devnet %s original=%s", label, sig)
				for range 44 {
					r, e = exec.Advance(ctx, chain, idx, sig)
					if e == nil && r.State != bo.MoveSending {
						break
					}
					if ctx.Err() != nil {
						break
					}
					time.Sleep(2 * time.Second)
				}
				if e != nil || r.State != bo.MoveDelivered || r.ActualFeeLamports != 5000 || r.FundedLamports != 0 {
					t.Fatal("original transaction", sig, r.State, e)
				}
				replay, e := exec.Advance(ctx, chain, idx, sig)
				if e != nil || replay.PayoutSignature != sig || replay.State != bo.MoveDelivered || ledgerCount(t, db, "solana_payout") != 1 || ledgerCount(t, db, "chain_transfer_event") != 1 {
					t.Fatal("recovery", e)
				}
				var slot int64
				if e = db.QueryRow("SELECT slot FROM chain_observed_transaction WHERE signature=?", sig).Scan(&slot); e != nil {
					t.Fatal(e)
				}
				t.Logf("Devnet %s delivered slot=%d atoms=%s fee=%d funding=%d", label, slot, r.AmountAtoms, r.ActualFeeLamports, r.FundedLamports)
			})
		}
	}
}
