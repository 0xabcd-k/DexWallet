//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const settlementBaseTreasury = "0xa59c992aa84657df4ebff6f04e11a1632f6db1fa"
const settlementBaseWallet = "0xecd14f7586f5053cecae148ae26309c2277d86a8"

func baseSettlementBalances(t *testing.T, db *sql.DB, balance, held string, vouchers, fees int) {
	t.Helper()
	var ok bool
	err := db.QueryRow(`SELECT balance_usd=? AND settlement_held_usd=? AND refund_held_usd=0 AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_base_settlement')=? AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_base_settlement_fee')=? AND
 (SELECT COUNT(*) FROM merchant_order WHERE state='paid')=1 FROM merchant_payable WHERE merchant_id=1`, balance, held, vouchers, fees).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected payable %s held %s principal vouchers %d fee vouchers %d: %v", balance, held, vouchers, fees, err)
	}
}

// Explicit nonce and fixed project wallets prevent accidental re-execution.
// Each asset requires a separate opt-in. Synthetic prices limit test funds.
func TestMerchantBaseETHSettlementSepolia(t *testing.T) {
	liveBaseSettlement(t, chainassets.BaseSepoliaETH, os.Getenv("DEXWALLET_TEST_BASE_SETTLEMENT_NONCE"))
}

func TestMerchantBaseUSDCSettlementSepolia(t *testing.T) {
	liveBaseSettlement(t, baseusdc.AssetID, os.Getenv("DEXWALLET_TEST_BASE_USDC_SETTLEMENT_NONCE"))
}

func liveBaseSettlement(t *testing.T, asset, nonceText string) {
	t.Helper()
	if nonceText == "" {
		t.Skip("explicit dedicated Sepolia settlement only")
	}
	nonce, err := strconv.ParseUint(nonceText, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	liveName := "base_settle_live"
	if asset == baseusdc.AssetID {
		liveName = "busdc_live"
	}
	ctx, db, ledger, svc, _ := settlementTreasuryFixture(t, liveName, true, settlementBaseTreasury, asset)
	seedSettlementPayable(t, ctx, db, ledger, svc, asset, settlementBaseWallet)
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: "https://sepolia.base.org"}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "base-settlement-test", AsOf: now - 10, ValidUntil: now + 600, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "1000000", EstimatedGas: "0"},
			{AssetID: baseusdc.AssetID, USDPerCoin: "10000", EstimatedGas: "0"}}}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	pending, err := chain.PendingBaseNonce(ctx, settlementBaseTreasury)
	if err != nil || pending != nonce {
		t.Fatal("unexpected pending nonce", pending, err)
	}
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_BASE_SETTLEMENT_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var hexKey string
	if json.Unmarshal(raw, &hexKey) != nil {
		t.Fatal("expected dedicated sponsor file")
	}
	key, err := crypto.HexToECDSA(strings.TrimPrefix(hexKey, "0x"))
	if err != nil || !strings.EqualFold(crypto.PubkeyToAddress(key.PublicKey).Hex(), settlementBaseTreasury) {
		t.Fatal("wrong dedicated test account")
	}
	defer key.D.SetInt64(0)
	id, q, r := submitSettlement(t, ctx, svc, chain, bo.SettlementConsent{FeePolicy: bo.SettlementPolicy(asset)})
	const ceiling = 10000000000000
	if r.Recipient != settlementBaseWallet || r.Sender != settlementBaseTreasury || r.AssetId != asset || r.UsdPerEth != "1000000" {
		t.Fatal("unexpected test terms", r)
	}
	if asset == baseusdc.AssetID {
		if r.UsdPerToken != "10000" || !r.NetWei.IsZero() || r.NetTokenAtoms <= 0 || r.NetTokenAtoms > 1000 || r.FeeCapWei.GreaterThan(decimal.NewFromInt(2000000000000)) {
			t.Fatal("unexpected test token terms", r)
		}
	} else if !r.NetWei.Add(r.FeeCapWei).Equal(decimal.NewFromInt(ceiling)) {
		t.Fatal("unexpected ETH terms", r)
	}
	r, err = svc.BaseSettlements().Sign(ctx, chain, id, q, "", key, big.NewInt(ceiling))
	if err != nil {
		t.Fatal("sign", err)
	}
	hash := r.PayoutSignature
	t.Logf("signed settlement=%s hash=%s net_wei=%s usdc_atoms=%d budget_wei=%s", id, hash, r.NetWei, r.NetTokenAtoms, r.FeeCapWei)
	var signedNonce string
	if err = db.QueryRow("SELECT nonce FROM base_payout WHERE id=? AND tx_hash=?", r.BasePayoutId.Int64, hash).Scan(&signedNonce); err != nil || signedNonce != nonceText {
		t.Fatal("incorrect signed nonce", signedNonce, err)
	}
	exec, err := bo.NewSepoliaBaseSettlements(db, strings.Repeat("i", 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Minute)
	defer cancel()
	for {
		r, err = exec.Advance(ctx, chain, id, hash, false)
		if err == nil && r.State != bo.SettlementPaying {
			break
		}
		if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Log("original transaction", err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("finality pending", hash, err)
		case <-time.After(15 * time.Second):
		}
	}
	if r.State != bo.SettlementSettled || !r.NetworkFeeWei.IsPositive() {
		t.Fatal("settlement outcome", r)
	}
	debit := r.NetWei.Add(decimal.Min(r.NetworkFeeWei, r.FeeCapWei)).Shift(-12).Add(decimal.New(r.NetTokenAtoms, -2)).Truncate(2)
	if asset == baseusdc.AssetID {
		var verified bool
		if err = db.QueryRow("SELECT transfer_log_index IS NOT NULL AND token_atoms=? AND wei_amount='0' FROM base_payout WHERE tx_hash=?", strconv.FormatInt(r.NetTokenAtoms, 10), hash).Scan(&verified); err != nil || !verified {
			t.Fatal("missing transfer evidence", err)
		}
	}
	if !r.ChargedUsd.Equal(debit) {
		t.Fatal("wrong debit", r.ChargedUsd, debit)
	}
	again, err := exec.Advance(ctx, chain, id, hash, false)
	if err != nil || again.State != bo.SettlementSettled || again.PayoutSignature != hash {
		t.Fatal("recovery", err)
	}
	baseSettlementBalances(t, db, decimal.RequireFromString("12.50").Sub(debit).StringFixed(2), "0", 1, 0)
	var attempts int
	if err = db.QueryRow("SELECT attempts FROM base_payout WHERE tx_hash=?", hash).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatal("duplicate broadcast", attempts, err)
	}
	t.Logf("finalized=%s actual_wei=%s charged_usd=%s released_usd=%s", hash, r.NetworkFeeWei, r.ChargedUsd, decimal.NewFromInt(10).Sub(debit))
}

// This node accepts the signed bytes, loses the response and advances the
// sender nonce before exposing the canonical receipt.
type uncertainBaseSettlement struct {
	*historicalBaseDeposit
	pending  uint64
	attempts int
	checked  *big.Int
}

func (n *uncertainBaseSettlement) PendingBaseNonce(context.Context, string) (uint64, error) {
	return n.pending, nil
}
func (n *uncertainBaseSettlement) CheckBaseChangeBudget(_ context.Context, tx *types.Transaction, _ string, cap *big.Int) error {
	if tx.Hash().Hex() != n.hash {
		return chainsend.ErrConflict
	}
	n.checked = cap
	return nil
}
func (n *uncertainBaseSettlement) SubmitBaseETH(_ context.Context, tx *types.Transaction) error {
	n.attempts++
	n.pending = tx.Nonce() + 1
	return errors.New("lost submission response")
}

func (n *uncertainBaseSettlement) SubmitBaseUSDC(ctx context.Context, tx *types.Transaction) error {
	return n.SubmitBaseETH(ctx, tx)
}

func observeBaseSettlement(t *testing.T, db *sql.DB, ctx context.Context, exec *bo.BaseSettlements, r bo.SolSettlement, success bool, price uint64) {
	t.Helper()
	var wire, request string
	if err := db.QueryRow("SELECT signed_tx,request_key FROM base_payout WHERE id=?", r.BasePayoutId.Int64).Scan(&wire, &request); err != nil {
		t.Fatal(err)
	}
	var tx types.Transaction
	if err := tx.UnmarshalBinary(hexutil.MustDecode(wire)); err != nil {
		t.Fatal(err)
	}
	if tx.Hash().Hex() != r.PayoutSignature || tx.Value().String() != r.NetWei.String() {
		t.Fatal("unexpected signed hash or native amount")
	}
	if r.AssetId == baseusdc.AssetID {
		to, atoms, ok := baseusdc.ParseTransfer(&tx)
		if !ok || strings.ToLower(to.Hex()) != r.Recipient || atoms.Cmp(big.NewInt(r.NetTokenAtoms)) != 0 {
			t.Fatal("USDC recipient or amount changed")
		}
	} else if strings.ToLower(tx.To().Hex()) != r.Recipient || len(tx.Data()) != 0 {
		t.Fatal("unexpected Base signed transfer")
	}
	e := returnEvidence(t, &tx, time.Now().Unix(), success)
	var receipt map[string]json.RawMessage
	if err := json.Unmarshal(e.Receipt, &receipt); err != nil {
		t.Fatal(err)
	}
	receipt["effectiveGasPrice"], _ = json.Marshal(hexutil.EncodeUint64(price))
	if success && price == 1000000000 {
		// L2 reaches its ceiling. One extra wei of L1 cost cannot increase the merchant charge.
		receipt["l1Fee"] = json.RawMessage(`"0x1"`)
	}
	e.Receipt, _ = json.Marshal(receipt)
	obs := &uncertainBaseSettlement{historicalBaseDeposit: &historicalBaseDeposit{hash: r.PayoutSignature,
		e: chainassets.BaseEvidence{Transaction: json.RawMessage("null"), Receipt: json.RawMessage("null")}}, pending: tx.Nonce()}
	conn := sqlx.NewSqlConnFromDB(db)
	send, err := chainsend.NewBase(conn, r.Sender, obs, chainreceipt.NewBase(conn, transaction.New(db), obs))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = send.Step(ctx, request); err == nil {
		t.Fatal("settlement without handler")
	}
	send.WithMerchantSettlement(exec.Settle)
	if _, err = send.CheckMerchantSettlement(ctx, request); !errors.Is(err, chainreceipt.ErrBaseHashAbsent) || obs.attempts != 0 {
		t.Fatal("check broadcast without a receipt", err)
	}
	if _, err = send.Step(ctx, request); !errors.Is(err, chainsend.ErrOutcomeUnknown) || obs.attempts != 1 || obs.checked == nil || obs.checked.Cmp(r.FeeCapWei.Sub(r.UsedFeeWei).BigInt()) != 0 {
		t.Fatal("lost acknowledgement and remaining limit", err, obs.checked)
	}
	if _, err = send.Step(ctx, request); !errors.Is(err, chainsend.ErrBaseNonceChanged) || obs.attempts != 1 {
		t.Fatal("rebroadcast after nonce advanced", err)
	}
	obs.e = e
	obs.e.Finalized = json.RawMessage(`{"number":"0x63","hash":"0x0000000000000000000000000000000000000000000000000000000000000001"}`)
	if _, err = send.CheckMerchantSettlement(ctx, request); !errors.Is(err, chainreceipt.ErrUnconfirmed) {
		t.Fatal("unfinalized payout", err)
	}
	obs.e.Finalized = e.Finalized
	if success && r.AssetId == baseusdc.AssetID {
		// A successful contract call on its own is not evidence of delivery.
		receipt["logs"] = json.RawMessage("[]")
		obs.e.Receipt, _ = json.Marshal(receipt)
		if _, err = send.CheckMerchantSettlement(ctx, request); err == nil {
			t.Fatal("missing USDC transfer log allowed settlement")
		}
		obs.e = e
	}
	if success && r.NetworkFeeWei.IsZero() && price == 200000000 {
		// Interrupt accounting after the independent receipt commit and the payable update.
		mustExec(t, db, "ALTER TABLE merchant_base_settlement_attempt ADD CONSTRAINT test_interrupted_settlement CHECK(voucher_id IS NULL)")
		if _, err = send.CheckMerchantSettlement(ctx, request); err == nil || !strings.Contains(err.Error(), "test_interrupted_settlement") {
			t.Fatal("failed to inject interrupted posting", err)
		}
		baseSettlementBalances(t, db, "12.50", "10", 0, 0)
		var saved bool
		if err = db.QueryRow(`SELECT COUNT(*)=1 FROM chain_observed_transaction WHERE network=? AND signature=?`, r.Network, r.PayoutSignature).Scan(&saved); err != nil || !saved {
			t.Fatal("missing saved receipt", err)
		}
		mustExec(t, db, "ALTER TABLE merchant_base_settlement_attempt DROP CHECK test_interrupted_settlement")
		obs.e = chainassets.BaseEvidence{} // Only the durable receipt is available on restart.
	}
	if _, err = send.CheckMerchantSettlement(ctx, request); err != nil {
		t.Fatal("final receipt", err)
	}
	if _, err = send.Step(ctx, request); err != nil || obs.attempts != 1 {
		t.Fatal("replayed outcome", err)
	}
}

func TestMerchantBaseETHSettlementExecution(t *testing.T) {
	baseSettlementExecution(t, chainassets.BaseSepoliaETH)
}

func TestMerchantBaseUSDCSettlementExecution(t *testing.T) {
	baseSettlementExecution(t, baseusdc.AssetID)
}

func baseSettlementExecution(t *testing.T, asset string) {
	token := asset == baseusdc.AssetID
	prefix := "bes_"
	if token {
		prefix = "bus_"
	}
	for _, scenario := range []string{"success", "over", "ordinary", "platform", "requote", "stop"} {
		t.Run(scenario, func(t *testing.T) {
			key, err := crypto.GenerateKey()
			if err != nil {
				t.Fatal(err)
			}
			from := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
			ctx, db, ledger, s, preview := settlementTreasuryFixture(t, prefix+scenario, true, from, asset)
			seedSettlementPayable(t, ctx, db, ledger, s, asset, settlementBaseWallet)
			nonce := new(atomic.Uint64)
			chain := baseReturnFeeNode(t, from, nonce)
			merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
			admin := bo.Actor{Realm: bo.Super}
			consent := bo.SettlementConsent{FeePolicy: bo.SettlementPolicy(asset)}
			if scenario == "success" {
				draft, e := preview.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
				if e != nil || draft.Id != 0 || draft.FeeCapWei.String() != "21000000000000" || draft.NetLamports != 0 {
					t.Fatal("read-only Base terms", draft, e)
				}
				if token {
					if !draft.NetWei.IsZero() || draft.NetTokenAtoms != 10161224 || draft.UsdPerToken != "0.98" || draft.UsdPerEth != "2000" || !draft.FirstReceiptFeeWei.IsZero() {
						t.Fatal("wrong USDC terms", draft)
					}
				} else if draft.NetWei.String() != "4979000000000000" {
					t.Fatal("unexpected ETH principal")
				}
				draft, e = s.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
				if e != nil {
					t.Fatal(e)
				}
				id, e := s.Idx(bo.SolSettlementRealm, draft.Id)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = preview.ApplySolSettlement(ctx, merchant, id, consent); e == nil {
					t.Fatal("disabled Base application")
				}
				other := bo.BaseUSDCSettlementGasPolicy
				if token {
					other = bo.BaseETHSettlementGasPolicy
				}
				for _, bad := range []bo.SettlementConsent{{}, {FeePolicy: other}, {FeePolicy: bo.USDCSettlementGasPolicy}, {FeePolicy: bo.SolSettlementGasPolicy}, {FeePolicy: consent.FeePolicy, FundingCapSOL: "0.01"}} {
					if _, e = s.ApplySolSettlement(ctx, merchant, id, bad); e == nil {
						t.Fatal("accepted invalid ETH consent", bad)
					}
				}
				baseSettlementBalances(t, db, "12.50", "0", 0, 0)
			}
			id, q, r := submitSettlement(t, ctx, s, chain, consent)
			if r.RequestFeeWei.String() != "21000000000000" || r.RequestFeeLamports != 0 {
				t.Fatal("wrong request terms", r)
			}
			baseSettlementBalances(t, db, "12.50", "10", 0, 0)
			exec := s.BaseSettlements()
			if _, err = exec.Sign(ctx, chain, id, q, "", key, big.NewInt(1)); err == nil {
				t.Fatal("operator fee ceiling ignored")
			}
			r, err = exec.Sign(ctx, chain, id, q, "", key, r.FeeCapWei.BigInt())
			if err != nil || r.State != bo.SettlementPaying {
				t.Fatal("Base sign", err)
			}
			hash := r.PayoutSignature
			if replay, e := exec.Sign(ctx, chain, id, q, "", key, r.FeeCapWei.BigInt()); e != nil || replay.PayoutSignature != hash {
				t.Fatal("sign replay", e)
			}
			if _, e := s.RequoteSolSettlement(ctx, merchant, chain, id, q); e == nil {
				t.Fatal("requoted while unresolved")
			}
			if _, e := exec.Advance(ctx, chain, id, "0xwrong", false); e == nil {
				t.Fatal("accepted wrong hash")
			}
			exec, err = bo.NewSepoliaBaseSettlements(db, strings.Repeat("i", 32))
			if err != nil {
				t.Fatal(err)
			}
			expected, fees := "9.96", 0
			if scenario != "success" && scenario != "over" {
				price := uint64(400000000)
				if scenario == "requote" {
					price = 1000000000
				}
				observeBaseSettlement(t, db, ctx, exec, r, false, price)
				r, err = exec.Find(ctx, id)
				if err != nil || r.State != bo.SettlementFeeReview || !r.UsedFeeWei.IsZero() {
					t.Fatal("awaiting fee attribution", r, err)
				}
				baseSettlementBalances(t, db, "12.50", "10", 0, 0)
				decision := bo.BaseSettlementDecision{Bearer: bo.BaseFeeMerchant, Operator: "accounting", Reason: "verified final revert", Next: bo.SettlementRetryReady}
				if scenario == "platform" {
					decision.Bearer = bo.BaseFeePlatform
				}
				if scenario == "stop" {
					decision.Next = bo.SettlementFailed
				}
				for range 2 {
					r, err = exec.Assess(ctx, id, hash, decision)
					if err != nil || r.State != decision.Next {
						t.Fatal("decision", r, err)
					}
				}
				if scenario == "stop" {
					baseSettlementBalances(t, db, "12.49", "0", 0, 1)
					return
				}
				nonce.Add(1)
				previous := hash
				switch scenario {
				case "ordinary":
					expected, fees = "9.98", 1
					baseSettlementBalances(t, db, "12.49", "9.99", 0, 1)
				case "platform":
					baseSettlementBalances(t, db, "12.50", "10", 0, 0)
					if !r.UsedFeeWei.IsZero() {
						t.Fatal("platform fee consumed authorization")
					}
				case "requote":
					fees = 1
					baseSettlementBalances(t, db, "12.46", "9.96", 0, 1)
					if _, err = exec.Sign(ctx, chain, id, q, hash, key, r.FeeCapWei.BigInt()); err == nil {
						t.Fatal("exhausted budget")
					}
					draft, e := s.RequoteSolSettlement(ctx, merchant, chain, id, q)
					if e != nil || token && draft.NetTokenAtoms != 10120408 || !token && draft.NetWei.String() != "4959000000000000" || draft.Recipient != settlementBaseWallet {
						t.Fatal("quote remaining hold", draft, e)
					}
					q, e = s.Idx(bo.SolSettlementQuoteRealm, draft.AcceptedQuoteId.Int64)
					if e != nil {
						t.Fatal(e)
					}
					if _, e = s.ConfirmSolSettlement(ctx, merchant, id, q, consent); e != nil {
						t.Fatal(e)
					}
					if _, e = s.ApproveSolSettlement(ctx, admin, chain, id, q, "rechecked original recipient"); e != nil {
						t.Fatal(e)
					}
					if _, e = s.RequestSolPayout(ctx, admin, chain, id, q); e != nil {
						t.Fatal(e)
					}
					previous = ""
				}
				r, err = exec.Sign(ctx, chain, id, q, previous, key, r.FeeCapWei.BigInt())
				if err != nil || r.PayoutSignature == hash {
					t.Fatal("retry", r, err)
				}
				if _, err = exec.Advance(ctx, chain, id, hash, true); err == nil {
					t.Fatal("superseded hash")
				}
				hash = r.PayoutSignature
			}
			if scenario == "over" {
				expected = "10.00"
				if token {
					// Whole USDC atoms leave the combined total just below 10 USD.
					expected = "9.99"
				}
				observeBaseSettlement(t, db, ctx, exec, r, true, 1000000000)
			} else {
				observeBaseSettlement(t, db, ctx, exec, r, true, 200000000)
			}
			done, e := exec.Advance(ctx, chain, id, hash, false)
			if e != nil || done.State != bo.SettlementSettled || done.ChargedUsd.StringFixed(2) != expected {
				t.Fatal("Base settled", done, e)
			}
			checkBalanced(t, ctx, s, reviewAdmin(t, db, s, testRun.Name("redis", prefix+scenario)))
			if token {
				var log int
				if err = db.QueryRow("SELECT transfer_log_index FROM base_payout WHERE tx_hash=?", hash).Scan(&log); err != nil || log != 5 {
					t.Fatal("USDC transfer log not bound to this payout", log, err)
				}
			}
			if scenario == "over" && (!done.UsedFeeWei.Equal(done.FeeCapWei) || !done.NetworkFeeWei.GreaterThan(done.UsedFeeWei)) {
				t.Fatal("lost overage or exceeded authorization")
			}
			baseSettlementBalances(t, db, decimal.RequireFromString("12.50").Sub(done.ChargedUsd).StringFixed(2), "0", 1, fees)
		})
	}
}

func TestMerchantBaseUSDCSettlementFirstReceipt(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	from := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	ctx, db, ledger, s, _ := settlementTreasuryFixture(t, "bus_first", true, from, baseusdc.AssetID)
	seedSettlementPayable(t, ctx, db, ledger, s, baseusdc.AssetID, settlementBaseWallet)
	nonce := new(atomic.Uint64)
	ordinary := baseReturnFeeNode(t, from, nonce)
	empty := baseTransferFeeRPC(t, from, nonce, nil, true)
	merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
	admin := bo.Actor{Realm: bo.Super}
	consent := bo.SettlementConsent{FeePolicy: bo.BaseUSDCSettlementGasPolicy}
	id, q, r := submitSettlement(t, ctx, s, ordinary, consent)
	// The higher gas estimate still fits the old ceiling. Losing the recipient
	// balance must trigger the newly applicable disclosure before signing.
	exec := s.BaseSettlements()
	if _, err = exec.Sign(ctx, empty, id, q, "", key, r.FeeCapWei.BigInt()); !errors.Is(err, chainassets.ErrBaseWithdrawalTermsChanged) {
		t.Fatal("new first receipt premium ignored", err)
	}
	baseSettlementBalances(t, db, "12.50", "10", 0, 0)
	mustExec(t, db, "UPDATE merchant_sol_settlement_quote SET accepted_at=UTC_TIMESTAMP(3)-INTERVAL 10 SECOND,expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE id=?", r.AcceptedQuoteId.Int64)
	draft, err := s.RequoteSolSettlement(ctx, merchant, empty, id, q)
	if err != nil || draft.FirstReceiptFeeWei.String() != "8500000000000" || draft.FeeCapWei.String() != "38000000000000" || draft.NetTokenAtoms != 10126530 {
		t.Fatal("first-receipt premium must be included once", draft, err)
	}
	q, err = s.Idx(bo.SolSettlementQuoteRealm, draft.AcceptedQuoteId.Int64)
	if err != nil {
		t.Fatal(err)
	}
	revised, err := s.ConfirmSolSettlement(ctx, merchant, id, q, consent)
	if err != nil || !revised.FirstReceiptFeeWei.Equal(draft.FirstReceiptFeeWei) {
		t.Fatal("revised disclosure not saved", err)
	}
	if _, err = s.ApproveSolSettlement(ctx, admin, empty, id, q, "checked first receipt cost"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RequestSolPayout(ctx, admin, empty, id, q); err != nil {
		t.Fatal(err)
	}
	// By signing time the wallet has received USDC. The principal stays fixed,
	// and the lower realized fee releases the unused part of the hold.
	r, err = exec.Sign(ctx, ordinary, id, q, "", key, draft.FeeCapWei.BigInt())
	if err != nil || r.NetTokenAtoms != draft.NetTokenAtoms {
		t.Fatal("unexpected first-receipt payout", err)
	}
	observeBaseSettlement(t, db, ctx, exec, r, true, 200000000)
	baseSettlementBalances(t, db, "2.57", "0", 1, 0)
}

func TestMerchantBaseETHSettlementMigration(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "base_settle_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(120); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, `INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state) VALUES
 (1,1,?,?,?,'approved'),(1,2,?,?,?,'approved')`, chainassets.SolanaDevnet, chainassets.SolanaDevnetSOL, settlementWallet, chainassets.BaseSepolia, chainassets.BaseSepoliaETH, settlementBaseWallet)
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state)
 VALUES(1,1,?,?,?,?,10,'100','fixture','sol',99995000,5000,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted')`, chainassets.SolanaDevnet, chainassets.SolanaDevnetSOL, settlementWallet, settlementTreasury)
	if err = m.Migrate(121); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	if err = db.QueryRow("SELECT net_lamports=99995000 AND fee_cap_lamports=5000 AND net_wei=0 AND fee_cap_wei=0 FROM merchant_sol_settlement WHERE address_version=1").Scan(&preserved); err != nil || !preserved {
		t.Fatal("legacy quote changed", err)
	}
	// 10 ETH minus a small fee exceeds signed BIGINT. Preserve every wei.
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,net_wei,fee_cap_wei,usd_per_eth)
 VALUES(1,2,?,?,?,?,20000,'','fixture','eth',0,0,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted',9999999999999999999,1,'2000')`, chainassets.BaseSepolia, chainassets.BaseSepoliaETH, settlementBaseWallet, settlementBaseTreasury)
	if _, err = db.Exec("UPDATE merchant_sol_settlement SET fee_cap_lamports=5000 WHERE address_version=2"); err == nil {
		t.Fatal("mixed fee units")
	}
	if err = m.Migrate(120); err == nil || !strings.Contains(err.Error(), "ck_sol_settlement_terms") {
		t.Fatal("unsafe downgrade", err)
	}
	var amount string
	if err = db.QueryRow("SELECT net_wei FROM merchant_sol_settlement WHERE address_version=2").Scan(&amount); err != nil || amount != "9999999999999999999" {
		t.Fatal("downgrade lost ETH terms", amount, err)
	}
}

func TestMerchantBaseUSDCSettlementMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "usdc_settle_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(121); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, `INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state) VALUES
 (1,1,?,?,?,'approved'),(1,2,?,?,?,'approved')`, chainassets.BaseSepolia, chainassets.BaseSepoliaETH, settlementBaseWallet, chainassets.BaseSepolia, baseusdc.AssetID, settlementBaseWallet)
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,net_wei,fee_cap_wei,usd_per_eth)
 VALUES(1,1,?,?,?,?,10,'','fixture','eth',0,0,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted',4979000000000000,21000000000000,'2000')`, chainassets.BaseSepolia, chainassets.BaseSepoliaETH, settlementBaseWallet, settlementBaseTreasury)
	for _, version := range []uint{122, 121, 122} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
		var kept bool
		if err = db.QueryRow("SELECT net_wei=4979000000000000 AND fee_cap_wei=21000000000000 AND net_token_atoms=0 FROM merchant_sol_settlement WHERE address_version=1").Scan(&kept); err != nil || !kept {
			t.Fatal("legacy ETH terms changed", err)
		}
	}
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,net_token_atoms,usd_per_token,fee_cap_wei,usd_per_eth,first_receipt_fee_wei)
 VALUES(1,2,?,?,?,?,10,'','fixture','usdc',0,0,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted',10126530,'0.98',38000000000000,'2000',8500000000000)`, chainassets.BaseSepolia, baseusdc.AssetID, settlementBaseWallet, settlementBaseTreasury)
	for _, bad := range []string{"net_wei=1", "fee_cap_lamports=1", "first_receipt_fee_wei=fee_cap_wei+1", "usd_per_token=''"} {
		if _, err = db.Exec("UPDATE merchant_sol_settlement SET " + bad + " WHERE address_version=2"); err == nil || !strings.Contains(err.Error(), "ck_sol_settlement_terms") {
			t.Fatal("invalid USDC terms", bad, err)
		}
	}
	if err = m.Migrate(121); err == nil || !strings.Contains(err.Error(), "ck_sol_settlement_terms") {
		t.Fatal("unsafe USDC downgrade", err)
	}
	var intact bool
	if err = db.QueryRow("SELECT net_token_atoms=10126530 AND first_receipt_fee_wei=8500000000000 FROM merchant_sol_settlement WHERE address_version=2").Scan(&intact); err != nil || !intact {
		t.Fatal("downgrade lost USDC terms", err)
	}
}
