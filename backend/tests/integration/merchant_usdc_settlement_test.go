//go:build integration

package integration

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/mr-tron/base58"
)

// Artificial prices keep transfers under one Devnet USDC and expose accidental
// use of parity or of the token price to value SOL.
func usdcSettlementPrices(t *testing.T, url, treasury, destination string) *chainassets.Service {
	t.Helper()
	now := time.Now().Unix()
	sponsor := &chainassets.SolanaDepositFeeConfig{Recipient: destination, FeePayer: treasury}
	config := chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: url}}, Timeout: 15 * time.Second,
		DepositQuotes: &chainassets.DepositQuoteConfig{
			Version: "merchant-usdc-settlement-fixture", AsOf: now - 20, ValidUntil: now + 300,
			SolanaSOL: sponsor, SolanaUSDC: sponsor, SolanaSOLReviewAfter: time.Minute, SolanaUSDCReviewAfter: time.Minute,
			Assets: []chainassets.DepositQuoteRate{
				{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "2000", EstimatedGas: "0"},
				{AssetID: chainassets.SolanaDevnetUSDC, USDPerCoin: "10.01", EstimatedGas: "0"},
			},
		}}
	chain, err := chainassets.New(config, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(chain.Close)
	return chain
}

const fixtureFunding = 754475
const fixtureFundingSOL = "0.000754475"

func TestMerchantUSDCSettlementExecution(t *testing.T) {
	for _, scenario := range []string{"existing", "create", "restored", "retry", "platform", "requote"} {
		t.Run(scenario, func(t *testing.T) {
			pub, key, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			treasury := base58.Encode(pub)
			ctx, db, ledger, s, preview := settlementTreasuryFixture(t, "usdcs_"+scenario, true, treasury, true)
			seedSettlementPayable(t, ctx, db, ledger, s, chainassets.SolanaDevnetUSDC, settlementWallet)
			_, node := refundRPC(t, chainassets.DepositPreview{AssetID: chainassets.SolanaDevnetUSDC, FeePayer: treasury, WalletAddress: settlementWallet, Recipient: settlementWallet})
			chain := usdcSettlementPrices(t, node.url, treasury, settlementWallet)
			create := scenario != "existing"
			node.missingATA.Store(create)
			node.funding.Store(fixtureFunding)
			node.fee.Store(5000)
			if scenario == "retry" {
				node.fee.Store(10000)
			}
			merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
			admin := bo.Actor{Realm: bo.Super}
			quote, err := preview.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
			if err != nil || quote.Id != 0 || quote.UsdPerSol != "2000" || quote.UsdPerToken != "10.01" || quote.NetLamports != 0 || (quote.FundingCapLamports > 0) != create {
				t.Fatal("read-only terms", quote, err)
			}
			consent := bo.SettlementConsent{FeePolicy: bo.USDCSettlementGasPolicy}
			if create {
				consent.FundingCapSOL = fixtureFundingSOL
			}
			if scenario == "create" {
				draft, e := s.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
				if e != nil {
					t.Fatal(e)
				}
				id, e := s.Idx(bo.SolSettlementRealm, draft.Id)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = preview.ApplySolSettlement(ctx, merchant, id, consent); e == nil {
					t.Fatal("SOL switch enabled a USDC application")
				}
				for _, bad := range []bo.SettlementConsent{{}, {FeePolicy: bo.SolSettlementGasPolicy, FundingCapSOL: fixtureFundingSOL}, {FeePolicy: bo.USDCSettlementGasPolicy}, {FeePolicy: bo.USDCSettlementGasPolicy, FundingCapSOL: "0.000754476"}} {
					if _, e = s.ApplySolSettlement(ctx, merchant, id, bad); e == nil {
						t.Fatal("missing or changed funding consent", bad)
					}
				}
				settlementBalances(t, db, "12.50", "0", 0, 0)
			}
			id, q, r := submitSettlement(t, ctx, s, chain, consent)
			settlementBalances(t, db, "12.50", "10", 0, 0)
			node.principal.Store(r.NetTokenAtoms)
			node.fee.Store(5000)
			exec := s.SolSettlements()
			if !create {
				if r.NetTokenAtoms != 998001 {
					t.Fatal("USDC net", r)
				}
				node.missingATA.Store(true)
				if _, e := exec.SignWithFundingLimit(ctx, chain, id, q, "", key, 5000, fixtureFunding); e == nil {
					t.Fatal("new ATA without consent")
				}
				node.missingATA.Store(false)
			} else {
				if _, e := exec.Sign(ctx, chain, id, q, "", key, 5000); e == nil {
					t.Fatal("missing operator funding cap")
				}
				node.funding.Store(fixtureFunding + 1)
				if _, e := exec.SignWithFundingLimit(ctx, chain, id, q, "", key, 5000, fixtureFunding+1); e == nil {
					t.Fatal("raised ATA budget")
				}
				node.funding.Store(fixtureFunding)
			}
			r, err = exec.SignWithFundingLimit(ctx, chain, id, q, "", key, 5000, fixtureFunding)
			if err != nil || r.State != bo.SettlementPaying {
				t.Fatal("sign", r, err)
			}
			sig := r.PayoutSignature
			if _, e := exec.Advance(ctx, chain, id, sig, true); !errors.Is(e, chainreceipt.ErrUnconfirmed) || node.submits.Load() != 0 {
				t.Fatal("check", e)
			}
			fees := 0
			if scenario == "retry" || scenario == "platform" || scenario == "requote" {
				node.failedSig.Store(sig)
				r, err = exec.Advance(ctx, chain, id, sig, true)
				if err != nil || r.State != bo.SettlementFeeReview || r.FundedLamports != 0 || r.NetworkFeeLamports != 5000 {
					t.Fatal("failure", r, err)
				}
				decision := bo.SolSettlementDecision{Bearer: bo.SolFeeMerchant, Operator: "reviewer", Reason: "verified nonpayment", Next: bo.SettlementRetryReady}
				if scenario == "platform" {
					decision.Bearer = bo.SolFeePlatform
				}
				r, err = exec.Assess(ctx, id, sig, decision)
				if err != nil || r.FundedLamports != 0 {
					t.Fatal("assessment", r, err)
				}
				if scenario == "platform" {
					settlementBalances(t, db, "12.50", "10", 0, 0)
				} else {
					fees = 1
					settlementBalances(t, db, "12.49", "9.99", 0, 1)
					node.fee.Store(5001)
					if _, e := exec.SignWithFundingLimit(ctx, chain, id, q, sig, key, 5001, fixtureFunding); e == nil {
						t.Fatal("used ATA cap for Gas")
					}
					node.fee.Store(5000)
				}
				node.block.Store(refundBlock{refundHash(1100), 1100, 850})
				previous := sig
				if scenario == "requote" {
					if _, e := exec.SignWithFundingLimit(ctx, chain, id, q, sig, key, 5000, fixtureFunding); e == nil {
						t.Fatal("exhausted fee cap")
					}
					draft, e := s.RequoteSolSettlement(ctx, merchant, chain, id, q)
					if e != nil || draft.NetTokenAtoms != 846258 {
						t.Fatal("reprice", draft, e)
					}
					q, e = s.Idx(bo.SolSettlementQuoteRealm, draft.AcceptedQuoteId.Int64)
					if e != nil {
						t.Fatal(e)
					}
					if _, e = s.ConfirmSolSettlement(ctx, merchant, id, q, bo.SettlementConsent{FeePolicy: consent.FeePolicy}); e == nil {
						t.Fatal("old funding consent reused")
					}
					if _, e = s.ConfirmSolSettlement(ctx, merchant, id, q, consent); e != nil {
						t.Fatal(e)
					}
					if _, e = s.ApproveSolSettlement(ctx, admin, chain, id, q, "confirmed new quote"); e != nil {
						t.Fatal(e)
					}
					if _, e = s.RequestSolPayout(ctx, admin, chain, id, q); e != nil {
						t.Fatal(e)
					}
					node.principal.Store(draft.NetTokenAtoms)
					previous = ""
				}
				r, err = exec.SignWithFundingLimit(ctx, chain, id, q, previous, key, 5000, fixtureFunding)
				if err != nil || r.PayoutSignature == sig {
					t.Fatal("retry", r, err)
				}
				sig = r.PayoutSignature
			}
			if scenario == "restored" {
				node.restoredATA.Store(true)
			}
			if _, e := exec.Advance(ctx, chain, id, sig, false); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
				t.Fatal("lost acknowledgement", e)
			}
			reopened, e := bo.NewDevnetSolSettlements(db, strings.Repeat("i", 32))
			if e != nil {
				t.Fatal(e)
			}
			funding := int64(fixtureFunding)
			if !create || scenario == "restored" {
				funding = 0
			}
			charged, balance := "9.99", "2.51"
			if scenario == "restored" {
				charged, balance = "8.49", "4.01"
			}
			for n := range 2 {
				done, e := reopened.Advance(ctx, chain, id, sig, n == 0 && scenario != "existing")
				if e != nil || done.State != bo.SettlementSettled || done.FundedLamports != funding || done.ChargedUsd.StringFixed(2) != charged || node.submits.Load() != 1 {
					t.Fatal("settled", done, e)
				}
				settlementBalances(t, db, balance, "0", 1, fees)
			}
		})
	}
}

// Explicitly scoped to two project-controlled Devnet wallets. No service
// configuration, real merchant balance or production price is used.
func TestMerchantUSDCSettlementDevnet(t *testing.T) {
	mode := os.Getenv("DEXWALLET_TEST_USDC_SETTLEMENT_DEVNET")
	if mode != "create" && mode != "existing" {
		t.Skip("dedicated Devnet test only")
	}
	const destination = "2wMpCDHWxDSfqyvfps8xEMHvYV8jbDn2B5RRQD3mu4Am"
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_SOL_SETTLEMENT_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var key ed25519.PrivateKey
	if json.Unmarshal(raw, &key) != nil || len(key) != ed25519.PrivateKeySize || base58.Encode(key.Public().(ed25519.PublicKey)) != settlementTreasury {
		t.Fatal("dedicated Devnet treasury required")
	}
	defer clear(key)
	ctx, db, ledger, s, _ := settlementTreasuryFixture(t, "usdcs_live", true, settlementTreasury, true)
	seedSettlementPayable(t, ctx, db, ledger, s, chainassets.SolanaDevnetUSDC, destination)
	chain := usdcSettlementPrices(t, "https://api.devnet.solana.com", settlementTreasury, destination)
	consent := bo.SettlementConsent{FeePolicy: bo.USDCSettlementGasPolicy}
	atoms, funding := int64(998001), int64(0)
	if mode == "create" {
		consent.FundingCapSOL = fixtureFundingSOL
		atoms, funding = 847257, fixtureFunding
	}
	id, q, r := submitSettlement(t, ctx, s, chain, consent)
	if r.NetTokenAtoms != atoms || r.FeeCapLamports != 5000 || r.FundingCapLamports != funding || r.AssetId != chainassets.SolanaDevnetUSDC || r.Recipient != destination {
		t.Fatal("unexpected test terms", r)
	}
	exec := s.SolSettlements()
	r, err = exec.SignWithFundingLimit(ctx, chain, id, q, "", key, 5000, funding)
	if err != nil {
		t.Fatal(err)
	}
	sig := r.PayoutSignature
	t.Logf("Devnet %s signature=%s usdc_atoms=%d", mode, sig, atoms)
	for range 45 {
		r, err = exec.Advance(ctx, chain, id, sig, false)
		if err == nil && r.State != bo.SettlementPaying {
			break
		}
		if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Log("original signature check", err)
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil || r.State != bo.SettlementSettled || r.UsedFeeLamports != 5000 || r.FundedLamports != funding || r.ChargedUsd.StringFixed(2) != "9.99" {
		t.Fatal(r, err)
	}
	if again, e := exec.Advance(ctx, chain, id, sig, false); e != nil || again.PayoutSignature != sig || again.State != bo.SettlementSettled {
		t.Fatal("replay", e)
	}
	settlementBalances(t, db, "2.51", "0", 1, 0)
	var slot int64
	if err = db.QueryRow("SELECT slot FROM chain_observed_transaction WHERE signature=?", sig).Scan(&slot); err != nil {
		t.Fatal(err)
	}
	t.Logf("slot=%d fee=%d funding=%d charged_usd=%s", slot, r.NetworkFeeLamports, r.FundedLamports, r.ChargedUsd.StringFixed(2))
}
