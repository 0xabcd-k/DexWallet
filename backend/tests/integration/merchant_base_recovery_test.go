//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/ethereum/go-ethereum/crypto"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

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
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type merchantBaseHistory struct {
	*historicalBaseDeposit
	used      bool
	preflight bool
	loseAck   bool
}

func (n merchantBaseHistory) MerchantBaseNonceUsed(_ context.Context, _ chainassets.DepositPreview, block string) (bool, error) {
	if block == "" {
		return n.used, nil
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
	for _, mode := range []string{"success", "revert", "used", "unknown", "unsent", "unsigned", "preflight", "lost_ack", "refund_revert"} {
		t.Run(mode, func(t *testing.T) {
			db, users := userDatabase(t, "merchant_"+coin+"_"+mode)
			seedBaseMerchant(t, db)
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
			step := func() error { _, e := w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil); return e }
			if mode == "success" {
				mustExec(t, db, "ALTER TABLE event_outbox ADD CONSTRAINT test_base_paid_event CHECK (kind <> 'merchant.base_paid')")
				if err := step(); err == nil {
					t.Fatal("failed event write committed")
				}
				var changed int
				if err := db.QueryRow("SELECT (SELECT COUNT(*) FROM ledger_voucher)+(SELECT COUNT(*) FROM merchant_payable)+(SELECT COUNT(*) FROM merchant_base_payment WHERE settled_at IS NOT NULL)").Scan(&changed); err != nil || changed != 0 {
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
     (SELECT COUNT(*) FROM event_outbox),(SELECT COUNT(*) FROM ledger_voucher)
     FROM merchant_base_payment b JOIN merchant_order m ON m.id=b.order_id JOIN base_deposit_order o ON o.quote_idx=b.quote_idx`).Scan(&state, &fee, &charge, &refund, &amount, &events, &vouchers)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "success" || mode == "refund_revert" {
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
				}
				checkBaseChangeRecovery(t, db, q, w, f.Change, refund, mode == "refund_revert")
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
				payer := user.Actor{UserID: 1}
				status, e := service.CheckoutStatus(ctx, original, payer)
				if e != nil || status.Base.FeeWei != fee || status.Base.RoundingUSD == "" || status.Base.OutsideWei == "" || status.Base.RefundFeeWei == "" {
					t.Fatal("payer cost statement", status.Base, e)
				}
				if mode == "success" {
					mustExec(t, db, "UPDATE base_payout SET merchant_return_fee_wei=NULL")
					legacy, e := service.CheckoutStatus(ctx, original, payer)
					if e != nil || legacy.Base.RefundFeeWei != status.Base.RefundFeeWei {
						t.Fatal("old confirmed refund evidence", legacy.Base, e)
					}
				}
				if state != "paid" || amount != "0.01" || charge == "" || refund == "" || events != 1 || vouchers != 1 {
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

func checkBaseChangeRecovery(t *testing.T, db *sql.DB, q chainassets.DepositPreview, w *deposit.BaseExecution, e chainassets.BaseEvidence, atoms string, failed bool) {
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
	key := chainsend.MerchantChangePrefix + q.QuoteIdx + ":0"
	wei, token := "0", atoms
	kind := chainreceipt.EVMLog
	if q.AssetID == chainassets.BaseSepoliaETH {
		wei, token, kind = atoms, "", chainreceipt.EVMValue
	}
	mustExec(t, db, `INSERT INTO base_payout(request_key,chain_id,sender,recipient,asset_id,wei_amount,token_atoms,nonce,gas_limit,fee_cap,tip_cap,signing_hash,signed_tx,tx_hash,state)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,'signed')`, key, tx.ChainId().Int64(), q.FeePayer, strings.ToLower(q.WalletAddress), q.AssetID, wei, token, tx.Nonce(), tx.Gas(), tx.GasFeeCap().String(), tx.GasTipCap().String(), types.NewLondonSigner(tx.ChainId()).Hash(&tx).Hex(), hexutil.Encode(raw), id)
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
	if err != nil || payments != 1 || due != atoms || state != "paid" || merchantUSD != "0.01" {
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
