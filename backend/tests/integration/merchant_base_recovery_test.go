//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/auth"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	transferlogic "github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	payouts "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type merchantBaseHistory struct {
	*historicalBaseDeposit
	used      bool
	preflight bool
	loseAck   bool
}

func (n merchantBaseHistory) MerchantBaseNonceUsed(ctx context.Context, q chainassets.DepositPreview, block string) (bool, error) {
	if block == "" {
		return n.used, nil
	}
	if q.CombinedBalanceUSD != "" {
		return n.BaseAuthorizationUsed(ctx, q, block)
	}
	var receipt struct{ BlockHash string }
	if err := json.Unmarshal(n.e.Receipt, &receipt); err != nil || block == "" || block != receipt.BlockHash {
		return false, errors.New("wrong authorization state block")
	}
	return n.used, nil
}

func (n merchantBaseHistory) BroadcastCheckedBase(_ context.Context, _ *types.Transaction, _ chainassets.DepositPreview, _ string, admit func() error) error {
	if !n.preflight {
		return errors.New("historical order cannot broadcast")
	}
	if n.loseAck {
		if err := admit(); err != nil {
			return err
		}
		return errLostBaseDepositAck
	}
	return apperror.New(apperror.Conflict, errors.New("current fee above cap"))
}

func TestMerchantBasePaymentRecovery(t *testing.T)    { checkMerchantBaseRecovery(t, "usdc") }
func TestMerchantBaseETHPaymentRecovery(t *testing.T) { checkMerchantBaseRecovery(t, "eth") }
func checkMerchantBaseRecovery(t *testing.T, coin string) {
	var f struct {
		Quote            chainassets.DepositPreview
		Signature, Wire  string
		Evidence, Change chainassets.BaseEvidence
	}
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/base-merchant-" + coin + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	wire, err := hexutil.Decode(f.Wire)
	if err != nil {
		t.Fatal(err)
	}
	var original types.Transaction
	if err = original.UnmarshalBinary(wire); err != nil {
		t.Fatal(err)
	}
	q := f.Quote
	modes := []string{"success", "revert", "used", "unknown", "unsent", "unsigned", "preflight", "lost_ack", "refund_revert", "grant_success", "grant_revert", "grant_refund_revert", "grant_exhausted", "grant_lost_ack"}
	modes = append(modes, "split_success", "split_preflight", "split_unsent", "split_revert", "split_platform", "split_lost_ack", "split_refund_revert", "split_exhausted")
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			db, users := userDatabase(t, "mb_"+coin+"_"+mode)
			seedBaseMerchant(t, db)
			combined := strings.HasPrefix(mode, "split_")
			funded := combined || strings.HasPrefix(mode, "grant_")
			mode := strings.TrimPrefix(strings.TrimPrefix(mode, "grant_"), "split_")
			platformFailure := mode == "platform"
			if platformFailure {
				mode = "revert"
			}
			q, signed, wireHex, signature := q, &original, f.Wire, f.Signature
			fresh := mode == "preflight" || mode == "lost_ack"
			if fresh {
				userKey, e := crypto.GenerateKey()
				if e != nil {
					t.Fatal(e)
				}
				platformKey, e := crypto.GenerateKey()
				if e != nil {
					t.Fatal(e)
				}
				q.WalletAddress = crypto.PubkeyToAddress(userKey.PublicKey).Hex()
				q.FeePayer = strings.ToLower(crypto.PubkeyToAddress(platformKey.PublicKey).Hex())
				q.Recipient = q.FeePayer
				now := time.Now()
				q.QuotedAt = now.UnixMilli()
				q.ExpiresAt = now.Add(30 * time.Second).UnixMilli()
				q.BaseValidBefore = now.Add(5 * time.Minute).Unix()
				proof, e := q.BaseAuthorization()
				if e != nil {
					t.Fatal(e)
				}
				sig, e := crypto.Sign(proof.Digest().Bytes(), userKey)
				if e != nil {
					t.Fatal(e)
				}
				sig[64] += 27
				signature = hexutil.Encode(sig)
				data, e := proof.Data(signature)
				if e != nil {
					t.Fatal(e)
				}
				raw := types.NewTx(&types.DynamicFeeTx{ChainID: original.ChainId(), To: original.To(), Nonce: original.Nonce(), Gas: 100000, GasFeeCap: big.NewInt(1000000), GasTipCap: big.NewInt(1), Data: data})
				signed, e = types.SignTx(raw, types.LatestSignerForChainID(raw.ChainId()), platformKey)
				if e != nil {
					t.Fatal(e)
				}
				encoded, e := signed.MarshalBinary()
				if e != nil {
					t.Fatal(e)
				}
				wireHex = hexutil.Encode(encoded)
			}
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at,base_quote_idx) VALUES(1,'order','Shop','Book',0.01,15,'chain,balance',?,'https://example.test','processing',TIMESTAMPADD(MINUTE,15,UTC_TIMESTAMP(3)),?)`, strings.Repeat("a", 32), q.QuoteIdx)
			if funded {
				q.BaseChangeGas = &chainassets.BaseChangeGasQuote{EstimateETH: "0.00001", BudgetETH: "0.00002", EstimateUSD: "0.02", BudgetUSD: "0.04"}
				a, e := q.BaseGasBudgets()
				if e != nil {
					t.Fatal(e)
				}
				q.BasePaymentCapUSD, q.BaseChangeCapUSD = a.PaymentUSD.StringFixed(2), a.ChangeUSD.StringFixed(2)
			}
			total := "0.01"
			var expectedHeld string
			if combined {
				expectedHeld = "0.27"
				if coin == "usdc" {
					// The archived USDC transaction has a sub-cent main fee limit.
					expectedHeld = "0.24"
				}
				q.CombinedBalanceUSD = "0.20"
				total = "0.21"
				mustExec(t, db, "UPDATE merchant_order SET amount_usd=?,methods='combined'", total)
			}
			snap, _ := json.Marshal(q)
			at := time.UnixMilli(q.QuotedAt).UTC()
			mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snap, time.UnixMilli(q.ExpiresAt).UTC(), at)
			var started sql.NullTime
			if mode != "unsent" && mode != "unsigned" && !fresh {
				started = sql.NullTime{Time: at, Valid: true}
			}
			mustExec(t, db, "INSERT INTO merchant_base_payment(quote_idx,order_id,payer_id,accepted_at,broadcast_started_at) VALUES(?,1,1,UTC_TIMESTAMP(3),?)", q.QuoteIdx, started)
			originalHash := signed.Hash().Hex()
			if mode == "unsigned" {
				mustExec(t, db, `INSERT INTO base_deposit_order(asset_id,quote_idx,user_signature,accepted_at,state,sponsor,signed_wire) VALUES(?,?,?,?,'accepted',?,'')`, q.AssetID, q.QuoteIdx, signature, at, q.FeePayer)
			} else {
				mustExec(t, db, `INSERT INTO base_deposit_order(asset_id,quote_idx,user_signature,accepted_at,state,sponsor,sponsor_nonce,signed_wire,tx_hash) VALUES(?,?,?,?,'signed',?,?,?,?)`, q.AssetID, q.QuoteIdx, signature, at, q.FeePayer, signed.Nonce(), wireHex, originalHash)
				mustExec(t, db, "INSERT INTO merchant_base_nonce(request_key,sender,nonce) VALUES(?,?,?)", "merchant-pay:"+q.QuoteIdx, q.FeePayer, original.Nonce())
			}
			n := merchantBaseHistory{historicalBaseDeposit: &historicalBaseDeposit{e: f.Evidence, hash: originalHash}, used: mode == "used", preflight: fresh, loseAck: mode == "lost_ack"}
			if mode == "revert" || mode == "used" {
				var receipt map[string]json.RawMessage
				if err := json.Unmarshal(n.e.Receipt, &receipt); err != nil {
					t.Fatal(err)
				}
				receipt["status"] = json.RawMessage(`"0x0"`)
				receipt["logs"] = json.RawMessage(`[]`)
				n.e.Receipt, _ = json.Marshal(receipt)
				n.e.CallTrace = nil
			}
			if mode == "unknown" || mode == "unsent" || fresh {
				n.e.Transaction, n.e.Receipt = json.RawMessage("null"), json.RawMessage("null")
			}
			ctx := context.Background()
			conn := sqlx.NewSqlConnFromDB(db)
			ledger := account.New(accounts.NewUserAccountModel(conn))
			w := deposit.NewBaseExecution(conn, transaction.New(db), ledger, n)
			if funded {
				tx := transaction.New(db)
				reserve := func() error {
					return tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
						return deposit.ReserveMerchantBaseGas(ctx, session, ledger, 1, q)
					})
				}
				mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',?)", q.BasePaymentCapUSD)
				if err := reserve(); !errors.Is(err, account.ErrInsufficientBalance) {
					t.Fatal("partial reserve", err)
				}
				var grants int
				if err := db.QueryRow("SELECT COUNT(*) FROM merchant_base_gas_grant").Scan(&grants); err != nil || grants != 0 {
					t.Fatal("partial grant left behind", grants, err)
				}
				mustExec(t, db, "UPDATE user_account SET balance=1 WHERE user_id=1")
				if err := reserve(); err != nil {
					t.Fatal(err)
				}
				if combined {
					if err = tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
						hold, e := ledger.Hold(ctx, session, account.HoldRequest{UserID: 1, BusinessID: 1, BusinessType: account.BusinessCombinedBasePrincipal, Amount: decimal.RequireFromString(q.CombinedBalanceUSD)})
						if e != nil {
							return e
						}
						_, e = session.ExecCtx(ctx, `INSERT INTO merchant_combined_base_quote(id,quote_idx,order_id,payer_id,balance_usd,snapshot_json,state,expires_at,reserved_at,principal_hold_id)
						  VALUES(1,?,1,1,?,?,'accepted',?,?,?)`, q.QuoteIdx, q.CombinedBalanceUSD, snap, time.UnixMilli(q.ExpiresAt).UTC(), at, hold)
						return e
					}); err != nil {
						t.Fatal(err)
					}
					mustExec(t, db, "UPDATE merchant_order SET combined_base_id=1")
				}
			}
			step := func() error { _, e := w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil); return e }
			if combined && mode == "revert" {
				// First replay a finalized revert while its wallet authorization is still valid.
				assertPending := func() {
					t.Helper()
					if err := step(); err != nil {
						t.Fatal(err)
					}
					var pending bool
					if err := db.QueryRow("SELECT state='processing' AND (SELECT held_balance FROM user_account WHERE user_id=1)=? FROM merchant_order", expectedHeld).Scan(&pending); err != nil || !pending {
						t.Fatal("released a still-usable or ambiguous authorization", err)
					}
				}
				var final map[string]json.RawMessage
				if e := json.Unmarshal(n.e.Finalized, &final); e != nil {
					t.Fatal(e)
				}
				// Archived token evidence omitted the head timestamp. Exercise the boundary
				// explicitly for both assets before moving past authorization expiry.
				final["timestamp"], _ = json.Marshal(hexutil.EncodeUint64(uint64(q.BaseValidBefore)))
				n.e.Finalized, _ = json.Marshal(final)
				assertPending()
				final["timestamp"], _ = json.Marshal(hexutil.EncodeUint64(uint64(q.BaseValidBefore + 1)))
				n.e.Finalized, _ = json.Marshal(final)
				if e := json.Unmarshal(final["hash"], &n.lookupBlock); e != nil {
					t.Fatal(e)
				}
				n.lookupQuote = q.QuoteIdx
				n.historicalBaseDeposit.used = true
				assertPending()
				n.historicalBaseDeposit.used = false
			}
			if mode == "success" {
				mustExec(t, db, "ALTER TABLE event_outbox ADD CONSTRAINT test_base_paid_event CHECK (kind <> 'merchant.base_paid')")
				if err := step(); err == nil {
					t.Fatal("failed event write committed")
				}
				var changed int
				if err := db.QueryRow("SELECT (SELECT COUNT(*) FROM ledger_voucher WHERE business_type NOT IN ('base_gas_fee','combined_base_principal'))+(SELECT COUNT(*) FROM merchant_payable)+(SELECT COUNT(*) FROM merchant_base_payment WHERE settled_at IS NOT NULL)").Scan(&changed); err != nil || changed != 0 {
					t.Fatal("partial settlement", changed, err)
				}
				mustExec(t, db, "ALTER TABLE event_outbox DROP CHECK test_base_paid_event")
			}
			if mode == "lost_ack" {
				if e := step(); !errors.Is(e, errLostBaseDepositAck) {
					t.Fatal("expected lost send response", e)
				}
				n.loseAck = false
				w = deposit.NewBaseExecution(conn, transaction.New(db), ledger, n)
			}
			for range 2 {
				if err := step(); err != nil {
					t.Fatal(err)
				}
			}
			var state, fee, charge, refund, amount string
			var events, vouchers int
			err := db.QueryRow(`SELECT m.state,o.actual_fee_wei,b.charged_atoms,b.refund_atoms,
     (SELECT COALESCE(SUM(balance_usd),0.00) FROM merchant_payable),
     (SELECT COUNT(*) FROM event_outbox),(SELECT COUNT(*) FROM ledger_voucher WHERE business_type NOT IN ('base_gas_fee','combined_base_principal'))
     FROM merchant_base_payment b JOIN merchant_order m ON m.id=b.order_id JOIN base_deposit_order o ON o.quote_idx=b.quote_idx`).Scan(&state, &fee, &charge, &refund, &amount, &events, &vouchers)
			if err != nil {
				t.Fatal(err)
			}
			client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
			defer client.Close()
			service, e := bo.New(bo.Config{AdminSecret: strings.Repeat("a", 32), MerchantSecret: strings.Repeat("m", 32)}, auth.Config{Secret: strings.Repeat("s", 32)}, conn, transaction.New(db), users, nil, client, "fee_replay", strings.Repeat("i", 32), nil, nil, true)
			if e != nil {
				t.Fatal(e)
			}
			original, e := service.Checkout(ctx, strings.Repeat("a", 32))
			if e != nil {
				t.Fatal(e)
			}
			if combined {
				attempt, err := service.CurrentCombinedBase(ctx, original, 1)
				if err != nil || attempt == nil || attempt.QuoteIdx != q.QuoteIdx || attempt.Quote.AssetID != q.AssetID || attempt.Quote.CombinedBalanceUSD != q.CombinedBalanceUSD || attempt.State != map[string]string{"processing": "accepted", "open": "failed", "paid": "settled"}[state] {
					t.Fatal("missing original payer receipt", state, err)
				}
				if private, err := service.CurrentCombinedBase(ctx, original, 2); err != nil || private != nil {
					t.Fatal("private split receipt exposed", err)
				}
			}
			if mode == "success" || mode == "refund_revert" || mode == "exhausted" {
				if mode == "success" {
					receipt, e := chainreceipt.VerifyBaseDeposit(f.Evidence, signed, q, signature)
					if e != nil {
						t.Fatal(e)
					}
					pos := receipt.Event.Instruction
					svc := chainreceipt.NewBase(conn, transaction.New(db), n.historicalBaseDeposit)
					request := chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, Hash: originalHash, LogIndex: &pos, AssetID: q.AssetID, Recipient: q.Recipient, Atoms: receipt.Event.Atoms}
					if q.AssetID == chainassets.BaseSepoliaETH {
						request.LogIndex = nil
						request.CallIndex = &pos
					}
					if _, e = svc.Record(ctx, request); e != nil {
						t.Fatal(e)
					}
					rejectMerchantAttribution(t, db, receipt.Event.Kind, "original", q.WalletAddress, q.Recipient, q.AssetID, receipt.Event.Atoms, originalHash, pos)
					checkRecoveredUSD(t, db, ledger, q, total)
				}
				if q.AssetID == chainassets.BaseSepoliaETH {
					// The wallet receives every unused wei; the merchant's dollar credit is fixed.
					cost, ok := new(big.Int).SetString(fee, 10)
					cap, err := q.BaseFeeLimitWei()
					if !ok || err != nil {
						t.Fatal(fee, err)
					}
					if cost.Cmp(cap) > 0 {
						cost.Set(cap)
					}
					if charge != cost.String() || refund != new(big.Int).Sub(cap, cost).String() {
						t.Fatal("native fee and refund", charge, refund, fee)
					}
				} else if combined {
					// Archived 0.012094 USDC gross covers 10,205 principal atoms.
					// 634,018,506,060 wei at USD 2,000 / 0.98 rounds down to 1,293 atoms.
					if charge != "1293" || refund != "596" {
						t.Fatal("USDC actual fee and full change", charge, refund, fee)
					}
				}
				checkBaseChangeRecovery(t, db, q, w, f.Change, refund, mode)
				if funded {
					checkGrantBalance(t, db, q, w, mode, fee, originalHash)
				}
				payer := user.Actor{UserID: 1}
				status, e := service.CheckoutStatus(ctx, original, payer)
				if e != nil || status.Base.FeeWei != fee || status.Base.RoundingUSD == "" || status.Base.OutsideWei == "" || status.Base.RefundFeeWei == "" {
					t.Fatal("payer cost statement", status.Base, e)
				}
				if funded && mode == "refund_revert" {
					var first types.Transaction
					if err := json.Unmarshal(f.Change.Transaction, &first); err != nil {
						t.Fatal(err)
					}
					prior := status.Base.PriorRefunds
					if len(prior) != 1 || prior[0].Attempt != 0 || prior[0].Hash != first.Hash().Hex() || prior[0].FeeWei == "" || status.Base.ChangeOutcome != "returned" || status.Base.ChangeChargedUSD == "" {
						t.Fatal("payer receipt after second attempt", status.Base)
					}
				}
				if mode == "success" && !funded {
					mustExec(t, db, "UPDATE base_payout SET merchant_return_fee_wei=NULL")
					legacy, e := service.CheckoutStatus(ctx, original, payer)
					if e != nil || legacy.Base.RefundFeeWei != status.Base.RefundFeeWei {
						t.Fatal("old confirmed refund evidence", legacy.Base, e)
					}
				}
				if state != "paid" || amount != total || charge == "" || refund == "" || events != 1 || vouchers != 1 {
					t.Fatal("success", state, amount, charge, refund, events, vouchers)
				}
			} else if mode == "unknown" || mode == "used" || mode == "lost_ack" {
				if state != "processing" || charge != "" || refund != "" || vouchers != 0 || events != 0 {
					t.Fatal("released uncertain payment", state, charge, refund)
				}
			} else if state != "open" || charge != "0" || refund != "0" || amount != "0.00" || events != 0 || vouchers != 0 || (mode == "revert" && (fee == "" || fee == "0")) {
				t.Fatal("failed settlement", state, fee, amount, charge, refund)
			}
			payer, e := users.FindUserByID(ctx, 1)
			if e != nil {
				t.Fatal(e)
			}
			policy, _, e := transferlogic.ReadPolicy(ctx, conn, payer)
			if e != nil || (state == "open") != policy.Used.IsZero() {
				t.Fatal("payer daily usage", state, policy, e)
			}
			if combined {
				if state != "open" && policy.Used.StringFixed(2) != total {
					t.Fatal("whole order limit", policy.Used)
				}
				if state == "processing" {
					var held string
					if err := db.QueryRow("SELECT CAST(held_balance AS DECIMAL(20,2)) FROM user_account WHERE user_id=1").Scan(&held); err != nil || held != expectedHeld {
						t.Fatal("lost acknowledgment released a hold", held, err)
					}
				}
			}
			if funded {
				if state != "paid" {
					if platformFailure {
						mode = "platform"
					}
					checkGrantBalance(t, db, q, w, mode, fee, originalHash)
				}
				return
			}
			page, e := ledger.Entries(ctx, 1, accounts.KindUSD, 0, 2)
			if e != nil || len(page.Entries) != 0 {
				t.Fatal("unexpected payer USD entry", page, e)
			}
		})
	}
}

// A restored payout observer has only historical reads. Any attempt to send
// (or sign) another transfer during these scenarios is a test failure.
type changeObserver struct{ *historicalBaseDeposit }

func (changeObserver) PendingBaseNonce(context.Context, string) (uint64, error) {
	return 0, errors.New("unexpected new nonce lookup")
}
func (changeObserver) SubmitBaseETH(context.Context, *types.Transaction) error {
	return errors.New("unexpected ETH submission")
}

func checkBaseChangeRecovery(t *testing.T, db *sql.DB, q chainassets.DepositPreview, w *deposit.BaseExecution, e chainassets.BaseEvidence, atoms, mode string) {
	t.Helper()
	ctx := context.Background()
	var tx types.Transaction
	if err := json.Unmarshal(e.Transaction, &tx); err != nil {
		t.Fatal(err)
	}
	raw, err := tx.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	id := tx.Hash().Hex()
	failed := mode == "refund_revert" || mode == "exhausted"
	if failed {
		var receipt map[string]json.RawMessage
		if err = json.Unmarshal(e.Receipt, &receipt); err != nil {
			t.Fatal(err)
		}
		receipt["status"] = json.RawMessage(`"0x0"`)
		receipt["logs"] = json.RawMessage("[]")
		e.Receipt, _ = json.Marshal(receipt)
	}
	node := changeObserver{&historicalBaseDeposit{e: e, hash: id}}
	conn := sqlx.NewSqlConnFromDB(db)
	send, err := chainsend.NewBase(conn, q.FeePayer, node, chainreceipt.NewBase(conn, transaction.New(db), node))
	if err != nil {
		t.Fatal(err)
	}
	send.WithChangeSettlement(w.SettleMerchantChange)
	key := chainsend.MerchantChangePrefix + q.QuoteIdx + ":0"
	wei, token := "0", atoms
	kind := chainreceipt.EVMLog
	if q.AssetID == chainassets.BaseSepoliaETH {
		wei, token, kind = atoms, "", chainreceipt.EVMValue
	}
	mustExec(t, db, `INSERT INTO base_payout(request_key,chain_id,sender,recipient,asset_id,wei_amount,token_atoms,nonce,gas_limit,fee_cap,tip_cap,signing_hash,signed_tx,tx_hash,state)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,'signed')`, key, tx.ChainId().Int64(), q.FeePayer, strings.ToLower(q.WalletAddress), q.AssetID, wei, token, tx.Nonce(), tx.Gas(), tx.GasFeeCap().String(), tx.GasTipCap().String(), types.NewLondonSigner(tx.ChainId()).Hash(&tx).Hex(), hexutil.Encode(raw), id)
	operatorFee := int64(6000000000000)
	if mode == "exhausted" {
		operatorFee = 30000000000000
	}
	if q.BasePaymentCapUSD != "" {
		mustExec(t, db, "UPDATE base_payout SET merchant_budget_wei='20000000000000' WHERE request_key=?", key)
		// Simulate a chargeable operator fee at this finalized block.
		node.e.OperatorFee = json.RawMessage(fmt.Sprintf(`"0x%064x"`, operatorFee))
	}
	node.e.Finalized = json.RawMessage(`{"number":"0x1","hash":"0x` + strings.Repeat("1", 64) + `"}`)
	_, err = w.MerchantChange(ctx, q.QuoteIdx, q.MerchantOrderIdx, nil, send, nil, nil)
	if !errors.Is(err, chainreceipt.ErrUnconfirmed) {
		t.Fatal("nonfinal change", err)
	}
	node.e.Finalized = e.Finalized
	result, err := w.MerchantChange(ctx, q.QuoteIdx, q.MerchantOrderIdx, nil, send, nil, nil)
	if err != nil || result == nil || result.TxHash != id {
		t.Fatal("refund result", result, err)
	}
	expectedFee := "268118933263"
	if q.AssetID == chainassets.BaseSepoliaETH {
		expectedFee = "442158738599"
	}
	if q.BasePaymentCapUSD != "" {
		w0, _ := new(big.Int).SetString(expectedFee, 10)
		var orig string
		if err := json.Unmarshal(e.OperatorFee, &orig); err != nil {
			t.Fatal(err)
		}
		b, _ := new(big.Int).SetString(orig[2:], 16)
		expectedFee = w0.Sub(w0, b).Add(w0, big.NewInt(operatorFee)).String()
	}
	if !result.MerchantReturnFeeWei.Valid || result.MerchantReturnFeeWei.String != expectedFee {
		t.Fatal("final refund fee", result.MerchantReturnFeeWei)
	}
	if failed {
		if result.State != chainsend.BaseFailed {
			t.Fatal(result.State)
		}
		if _, err = w.MerchantChange(ctx, q.QuoteIdx, q.MerchantOrderIdx, nil, send, nil, nil); err == nil {
			t.Fatal("successor needs platform authorization")
		}
		if mode == "exhausted" {
			if err = w.ResolveMerchantGas(ctx, q.QuoteIdx, "change", id, "ordinary", "necessary original refund"); err != nil {
				t.Fatal(err)
			}
			testKey, err := crypto.GenerateKey()
			if err != nil {
				t.Fatal(err)
			}
			_, err = w.MerchantChange(ctx, q.QuoteIdx, q.MerchantOrderIdx, nil, send, big.NewInt(operatorFee), testKey)
			if err == nil || !strings.Contains(err.Error(), "authorization exhausted") {
				t.Fatal("exhausted retry", err)
			}
		}
	} else {
		again, e := w.MerchantChange(ctx, q.QuoteIdx, q.MerchantOrderIdx, nil, send, nil, nil)
		if e != nil || again.State != chainsend.BaseConfirmed || again.TxHash != id {
			t.Fatal("refund replay", again, e)
		}
		rejectMerchantAttribution(t, db, kind, "change", q.FeePayer, q.WalletAddress, q.AssetID, atoms, id, int(again.TransferLogIndex.Int64))
	}
	var payments int
	var due, state, merchantUSD string
	err = db.QueryRow(`SELECT (SELECT COUNT(*) FROM base_payout),b.refund_atoms,m.state,(SELECT balance_usd FROM merchant_payable WHERE merchant_id=m.merchant_id)
 FROM merchant_base_payment b JOIN merchant_order m ON m.base_quote_idx=b.quote_idx WHERE b.quote_idx=?`, q.QuoteIdx).Scan(&payments, &due, &state, &merchantUSD)
	total := "0.01"
	if q.CombinedBalanceUSD != "" {
		total = "0.21"
	}
	if err != nil || payments != 1 || due != atoms || state != "paid" || merchantUSD != total {
		t.Fatal("refund altered merchant payment", payments, due, state, merchantUSD, err)
	}
}

func rejectMerchantAttribution(t *testing.T, db *sql.DB, kind, key, from, to, asset, atoms, hash string, index int) {
	t.Helper()
	res, err := db.Exec("INSERT INTO chain_receive_address(network,owner,route) VALUES(?,?,'single_use')", chainassets.BaseSepolia, strings.ToLower(to))
	if err != nil {
		t.Fatal(err)
	}
	address, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at) VALUES(?,?,'','merchant_payment',1,?,?,?,1,4102444800)`, key, address, strings.ToLower(from), asset, atoms)
	_, err = chainreceipt.NewAttribution(sqlx.NewSqlConnFromDB(db), nil).Match(context.Background(), chainreceipt.EventKey{Network: chainassets.BaseSepolia, Signature: hash, Kind: kind, Index: index})
	if !errors.Is(err, chainreceipt.ErrReceiveConflict) {
		t.Fatal("second receipt claim", key, err)
	}
}

func checkGrantBalance(t *testing.T, db *sql.DB, q chainassets.DepositPreview, w *deposit.BaseExecution, mode, fee, mainHash string) {
	t.Helper()
	ctx := context.Background()
	if mode == "lost_ack" {
		var open int
		if err := db.QueryRow("SELECT COUNT(*) FROM merchant_base_gas_grant WHERE outcome=''").Scan(&open); err != nil || open != 2 {
			t.Fatal("ambiguous payment released funds", open, err)
		}
		return
	}
	check := func(purpose, outcome, charge string) {
		t.Helper()
		var got, amount string
		if err := db.QueryRow("SELECT outcome,COALESCE(CAST(charged_usd AS CHAR),'') FROM merchant_base_gas_grant WHERE quote_idx=? AND purpose=?", q.QuoteIdx, purpose).Scan(&got, &amount); err != nil || got != outcome || amount != charge {
			t.Fatal(purpose, got, amount, outcome, charge, err)
		}
	}
	actual, _ := decimal.NewFromString(fee)
	rate, _ := decimal.NewFromString(q.GasUSDPerCoin)
	net := decimal.Zero
	switch mode {
	case "unsent", "preflight":
		check("payment", "not_executed", "0.00")
		check("change", "not_executed", "0.00")
	case "revert", "platform":
		check("change", "not_executed", "0.00")
		check("payment", "", "")
		if e := w.ResolveMerchantGas(ctx, q.QuoteIdx, "payment", "0x"+strings.Repeat("f", 64), "ordinary", "evidence"); e == nil {
			t.Fatal("accepted unrelated transaction")
		}
		decision, outcome := "ordinary", "ordinary_failure"
		if (q.AssetID == baseusdc.AssetID && q.CombinedBalanceUSD == "") || mode == "platform" {
			decision, outcome = "platform_fault", "platform_fault"
		} else {
			cap, _ := decimal.NewFromString(q.BasePaymentCapUSD)
			net = decimal.Min(actual.Shift(-18).Mul(rate).Truncate(2), cap)
		}
		for range 2 {
			if e := w.ResolveMerchantGas(ctx, q.QuoteIdx, "payment", mainHash, decision, "evidence"); e != nil {
				t.Fatal(e)
			}
		}
		check("payment", outcome, net.StringFixed(2))
	case "exhausted":
		net = decimal.RequireFromString(q.BaseChangeCapUSD)
		check("payment", "covered_on_chain", "0.00")
		check("change", "budget_used", net.StringFixed(2))
	case "refund_revert":
		var hash string
		if err := db.QueryRow("SELECT tx_hash FROM base_payout").Scan(&hash); err != nil {
			t.Fatal(err)
		}
		check("payment", "covered_on_chain", "0.00")
		decision, opposite := "ordinary", "platform_fault"
		if q.AssetID == baseusdc.AssetID {
			decision, opposite = opposite, decision
		}
		for range 2 {
			if err := w.ResolveMerchantGas(ctx, q.QuoteIdx, "change", hash, decision, "original return reverted"); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.ResolveMerchantGas(ctx, q.QuoteIdx, "change", hash, opposite, "different evidence"); err == nil {
			t.Fatal("reclassified a settled cost")
		}
		check("change", "", "")
		var used, firstCost string
		if err := db.QueryRow("SELECT g.used_wei,p.merchant_return_fee_wei FROM merchant_base_gas_grant g CROSS JOIN base_payout p WHERE g.purpose='change'").Scan(&used, &firstCost); err != nil {
			t.Fatal(err)
		}
		if decision == "platform_fault" {
			firstCost = "0"
		}
		if used != firstCost {
			t.Fatal("duplicate or incorrectly attributed retry cost", used, firstCost)
		}
		// Exercise the settlement callback at the verified-receipt boundary for
		// a second attempt. Its reserve can use only the original remaining wei.
		budgets, err := q.BaseGasBudgets()
		if err != nil {
			t.Fatal(err)
		}
		first, _ := new(big.Int).SetString(firstCost, 10)
		left := new(big.Int).Sub(budgets.ChangeWei, first)
		const secondCost = "9000000000000"
		key := chainsend.MerchantChangePrefix + q.QuoteIdx + ":1"
		secondHash := "0x" + strings.Repeat("b", 64)
		mustExec(t, db, `INSERT INTO base_payout(request_key,chain_id,sender,recipient,asset_id,wei_amount,token_atoms,nonce,gas_limit,fee_cap,tip_cap,signing_hash,signed_tx,tx_hash,state,merchant_budget_wei)
			SELECT ?,chain_id,sender,recipient,asset_id,wei_amount,token_atoms,nonce+1,gas_limit,fee_cap,tip_cap,signing_hash,signed_tx,?,'signed',? FROM base_payout WHERE tx_hash=?`, key, secondHash, left.String(), hash)
		mustExec(t, db, "UPDATE merchant_base_payment SET refund_attempt=1 WHERE quote_idx=?", q.QuoteIdx)
		p, err := payouts.NewBasePayoutModel(sqlx.NewSqlConnFromDB(db)).FindOneByRequestKey(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		out := chainreceipt.Stored{Receipt: chainreceipt.Receipt{Transaction: chainreceipt.Transaction{Signature: secondHash, FeePayer: p.Sender, FeeAtoms: secondCost, Slot: 1}}}
		for range 2 {
			if err = w.SettleMerchantChange(ctx, p, out, nil); err != nil {
				t.Fatal(err)
			}
		}
		out.Receipt.Transaction.FeeAtoms = "1"
		if err = w.SettleMerchantChange(ctx, p, out, nil); err == nil {
			t.Fatal("accepted changed final fee")
		}
		net = decimal.RequireFromString(firstCost).Add(decimal.RequireFromString(secondCost)).Shift(-18).Mul(rate).Truncate(2)
		check("change", "returned", net.StringFixed(2))
	case "success":
		check("payment", "covered_on_chain", "0.00")
		net = decimal.RequireFromString("0.01")
		check("change", "returned", "0.01")
	}
	if q.CombinedBalanceUSD != "" && (mode == "success" || mode == "refund_revert" || mode == "exhausted") {
		net = net.Add(decimal.RequireFromString(q.CombinedBalanceUSD))
	}
	var available, held string
	if err := db.QueryRow("SELECT CAST(balance AS DECIMAL(20,2)),CAST(held_balance AS DECIMAL(20,2)) FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil || held != "0.00" || available != decimal.NewFromInt(1).Sub(net).StringFixed(2) {
		t.Fatal("settled payer balance", available, held, err)
	}
}
