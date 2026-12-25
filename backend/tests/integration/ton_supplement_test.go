//go:build integration

package integration

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/ton/jetton"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Use the stored Testnet block and execution facts, substituting an isolated
// wallet, amount and message for each simulated transfer in that block.
func tonPairProof(t *testing.T, token bool, payer *address.Address, amount, pos uint64, memo string, relay bool) (chainreceipt.TONRequest, *tonReceiptSource) {
	return tonPairTo(t, token, payer, amount, pos, memo, relay, "", "")
}

func tonPairTo(t *testing.T, token bool, payer *address.Address, amount, pos uint64, memo string, relay bool, owner, receiver string) (chainreceipt.TONRequest, *tonReceiptSource) {
	t.Helper()
	name := "ton-collection-native"
	if token {
		name = "ton-collection-jetton"
	}
	req, src := tonReceiptFixture(t, name)
	decode := func(raw json.RawMessage) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m["transactions"].([]any)[0].(map[string]any)
	}
	encode := func(m map[string]any) json.RawMessage {
		raw, err := json.Marshal(map[string]any{"transactions": []any{m}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	content := func(body *cell.Cell) map[string]string {
		return map[string]string{"hash": hex.EncodeToString(body.Hash()), "body": base64.StdEncoding.EncodeToString(body.ToBOC())}
	}
	recv, parent := decode(src.proof.Transaction), decode(src.proof.Parent)
	in, pin := recv["in_msg"].(map[string]any), parent["in_msg"].(map[string]any)
	req.Hash, req.Atoms = fmt.Sprintf("%064x", pos), strconv.FormatUint(amount, 10)
	recv["hash"], recv["lt"] = req.Hash, strconv.FormatUint(111185131000000+pos, 10)
	if owner != "" {
		req.Recipient = owner
		recv["account"], in["destination"] = receiver, receiver
		if token {
			src.proof.Wallet = tonShortfallWallet(receiver)
		}
	}
	parent["hash"] = fmt.Sprintf("%064x", pos+20)
	in["hash"] = fmt.Sprintf("%064x", pos+40)
	body := cell.BeginCell()
	if memo != "" {
		body.MustStoreUInt(0, 32).MustStoreStringSnake(memo)
	}
	payload := body.EndCell()
	if !token {
		pin["destination"], parent["account"], in["source"] = payer.StringRaw(), payer.StringRaw(), payer.StringRaw()
		in["value"], in["message_content"] = req.Atoms, content(payload)
		recv["description"].(map[string]any)["credit_ph"].(map[string]any)["credit"] = req.Atoms
		parent["description"].(map[string]any)["action"].(map[string]any)["msgs_created"] = 1
		if relay {
			internal := map[string]any{}
			for k, v := range in {
				internal[k] = v
			}
			internal["source"], internal["destination"], internal["hash"] = req.Recipient, payer.StringRaw(), fmt.Sprintf("%064x", pos+60)
			parent["in_msg"] = internal
		}
	} else {
		req.AssetID = chainassets.TONDepositTestUSDT
		src.catalog = []chainassets.Network{{ID: chainassets.TONTestnet, Family: chainassets.TON, Assets: []chainassets.Asset{{ID: req.AssetID, Origin: chainassets.TestFixture, Decimals: 6, Contract: chainassets.TONDepositTestMaster}}}}
		dest, err := address.ParseRawAddr(req.Recipient)
		if err != nil {
			t.Fatal(err)
		}
		response := payer
		if relay {
			response = dest
		}
		pin["source"] = payer.StringRaw()
		sent, err := tlb.ToCell(jetton.TransferPayload{QueryID: pos, Amount: tlb.FromNanoTONU(amount), Destination: dest, ResponseDestination: response, ForwardTONAmount: tlb.FromNanoTONU(1), ForwardPayload: payload})
		if err != nil {
			t.Fatal(err)
		}
		pin["message_content"] = content(sent)
		internal := cell.BeginCell().MustStoreUInt(0x178d4519, 32).MustStoreUInt(pos, 64).MustStoreCoins(amount).MustStoreAddr(payer).MustStoreAddr(response).MustStoreCoins(1).MustStoreBoolBit(true).MustStoreRef(payload).EndCell()
		in["message_content"] = content(internal)
	}
	parent["out_msgs"] = []any{in}
	src.proof.Transaction, src.proof.Parent = encode(recv), encode(parent)
	return req, src
}

func TestTONReceiptSupplement(t *testing.T) {
	for _, tc := range []struct {
		name  string
		token bool
		route string
	}{
		{"ton_dedicated", false, chainreceipt.SingleUseAddress}, {"usdt_memo", true, chainreceipt.TONMemo},
		{"ton_memo", false, chainreceipt.TONMemo}, {"usdt_dedicated", true, chainreceipt.SingleUseAddress},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db, _, svc, _ := settlementFixture(t, tc.name, false)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, svc, testRun.Name("redis", tc.name))
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			idx, err := svc.Idx(bo.Product, 1)
			if err != nil {
				t.Fatal(err)
			}
			pub, key, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			payer, err := wallet.AddressFromPubKey(pub, wallet.V4R2, wallet.DefaultSubwallet)
			if tc.token {
				payer, err = wallet.AddressFromPubKey(pub, wallet.ConfigV5R1Final{NetworkGlobalID: -3}, 0)
			}
			if err != nil {
				t.Fatal(err)
			}
			owner, public := payer.StringRaw(), hex.EncodeToString(pub)
			sign := func(text string) string { return hex.EncodeToString(ed25519.Sign(key, []byte(text))) }
			memo := ""
			if tc.route == chainreceipt.TONMemo {
				memo = "dw:" + strings.Repeat("a", 32)
			}
			conn := sqlx.NewSqlConnFromDB(db)
			record := func(pos, amount uint64, comment string, sponsored bool) chainreceipt.Receipt {
				t.Helper()
				req, src := tonPairProof(t, tc.token, payer, amount, pos, comment, sponsored)
				entry, e := chainreceipt.NewTON(conn, transaction.New(db), src).Record(ctx, req)
				if e != nil {
					t.Fatal(pos, e)
				}
				return entry.Receipt
			}
			// Logical times 6 to 9 are in the same historical shard block.
			next := record(7, 299999, memo, false)
			first := record(6, 700001, memo, false)
			tagged := record(8, 299999, "dw:"+strings.Repeat("b", 32), false)
			reserved := record(9, 299999, memo, true)
			a, q, _ := collectionSetup(db, first)
			q.Purpose, q.Atoms = chainreceipt.ReceiveMerchantPayment, "1000000"
			if err = a.Register(ctx, q.Network, q.Recipient, tc.route); err != nil {
				t.Fatal(err)
			}
			if _, err = a.Open(ctx, q); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=?,expires_at=?,payment_reference=? WHERE request_key=?", 1795257327, 1795257328, memo, q.Key)
			read := func() map[string]bo.AdminException {
				t.Helper()
				rows, _, _, e := svc.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
				if e != nil {
					t.Fatal(e)
				}
				out := map[string]bo.AdminException{}
				for _, r := range rows {
					out[r.Signature] = r
				}
				return out
			}
			rows := read()
			r, b := rows[first.Transaction.Signature], rows[next.Transaction.Signature]
			if !r.CanPrepareSupplement || !b.CanPrepareSupplement || r.ReceiptMint != first.Event.Mint {
				t.Fatal("missing TON pair", r, b)
			}
			cmd := bo.ReceiptMatch{EventIdx: r.Idx, RequestIdx: r.RequestIdx, Signature: r.Signature, Reason: "two final TON receipts"}
			for _, bad := range []chainreceipt.Receipt{tagged, reserved} {
				other := rows[bad.Transaction.Signature]
				if other.Idx == "" || other.CanPrepareSupplement || svc.PrepareTONSupplement(ctx, admin, cmd, other.Idx) == nil {
					t.Fatal("reserved or foreign memo", other)
				}
			}
			reverse := cmd
			reverse.EventIdx, reverse.Signature = b.Idx, b.Signature
			if svc.PrepareTONSupplement(ctx, admin, reverse, r.Idx) == nil {
				t.Fatal("reversed order")
			}
			if err = svc.PrepareTONSupplement(ctx, admin, cmd, b.Idx); err != nil {
				t.Fatal(err)
			}
			if rows = read(); len(rows) != 4 || rows[r.Signature].SupplementPartnerIdx != b.Idx {
				t.Fatal("premature attribution")
			}
			label, scope := "TON", "Decimals: 9"
			if tc.token {
				label, scope = "TON test USDT", "Master: "+chainassets.TONDepositTestMaster+"\nDecimals: 6"
			}
			prefix := func(action string) string {
				return fmt.Sprintf("DexWallet %s %s v1\nNetwork: ton-testnet (-3)\n%s\nAccount: %s\nWallet: %s\n", label, action, scope, idx, owner)
			}
			until := time.Now().Unix() + 240
			deadline := fmt.Sprintf("Valid until (Unix): %d", until)
			proof := sign(prefix("supplement inquiry") + "Read paired receipts only. No allocation, payment or fee authorization.\n" + deadline)
			list, _, err := svc.ListTONSupplements(ctx, actor, owner, q.AssetID, public, proof, until, 1)
			if err != nil || len(list) != 1 || list[0].Confirmed || list[0].Memo != memo {
				t.Fatal(list, err)
			}
			v := list[0]
			memoLine := ""
			if memo != "" {
				memoLine = "\nMemo: " + memo
			}
			message := prefix("supplement") + fmt.Sprintf("Collector: %s%s\nMerchant: %s\nRequest: %s\nProposal: %s\nFirst: %s %s 0 700001\nSecond: %s %s 0 299999\nTotal atoms: 1000000\nApply these two receipts only. No new transfer or fee.\n%s", q.Recipient, memoLine, r.MerchantIdx, r.RequestIdx, v.ProposalIdx, r.Idx, r.Signature, b.Idx, b.Signature, deadline)
			confirm := func(pub, sig string) error {
				_, e := svc.ConfirmTONSupplement(ctx, actor, r.RequestIdx, v.ProposalIdx, pub, sig, until)
				return e
			}
			signature := sign(message)
			wrong := strings.Repeat("0", 64)
			if confirm(public, proof) == nil || confirm(wrong, signature) == nil || confirm(public, sign(strings.Replace(message, scope, "Decimals: 0", 1))) == nil {
				t.Fatal("wrong signature scope")
			}
			if memo != "" && confirm(public, sign(strings.Replace(message, memo, "dw:"+strings.Repeat("b", 32), 1))) == nil {
				t.Fatal("different memo")
			}
			for range 2 {
				if err = confirm(public, signature); err != nil {
					t.Fatal(err)
				}
			}
			if confirm(wrong, signature) == nil {
				t.Fatal("different public key on replay")
			}
			if rows = read(); len(rows) != 2 || rows[r.Signature].Idx != "" || rows[b.Signature].Idx != "" {
				t.Fatal("wrong pending receipts")
			}
			line := reconciledReceipt(t, ctx, svc, admin, cmd.EventIdx)
			if line.PartnerIdx == "" || !line.Amounts.Allocated.Equal(line.Amounts.Received) || !line.Amounts.Pending.IsZero() {
				t.Fatal("first receipt", line)
			}
			partner := reconciledReceipt(t, ctx, svc, admin, line.PartnerIdx)
			if partner.PartnerIdx != line.EventIdx || partner.RequestIdx != line.RequestIdx || line.Amounts.Allocated.Add(partner.Amounts.Allocated).String() != q.Atoms {
				t.Fatal("supplement allocation", line, partner)
			}
			result, err := a.Find(ctx, q.Key)
			if err != nil || result.Event == nil || result.Event.Signature != r.Signature || result.Supplement == nil || result.Supplement.Signature != b.Signature || result.Reference != memo {
				t.Fatal(result, err)
			}
			var vouchers int
			if err = db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&vouchers); err != nil || vouchers != 0 {
				t.Fatal("unexpected ledger change", vouchers, err)
			}
		})
	}
}
