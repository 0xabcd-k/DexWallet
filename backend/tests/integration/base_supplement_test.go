//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func directBaseEvidenceInBlock(t *testing.T, tx *types.Transaction, now int64, hashes []string, i int) chainassets.BaseEvidence {
	t.Helper()
	e := returnEvidence(t, tx, now, true)
	var block map[string]any
	if err := json.Unmarshal(e.Block, &block); err != nil {
		t.Fatal(err)
	}
	block["transactions"] = hashes
	encoded, err := json.Marshal(block)
	if err != nil {
		t.Fatal(err)
	}
	e.Block, e.Finalized = encoded, encoded
	position := func(raw []byte) []byte {
		return bytes.ReplaceAll(raw, []byte(`"transactionIndex":"0x0"`), []byte(`"transactionIndex":"`+hexutil.EncodeUint64(uint64(i))+`"`))
	}
	e.Transaction, e.Receipt = position(e.Transaction), position(e.Receipt)
	logIndex := 5 + i
	e.Receipt = bytes.Replace(e.Receipt, []byte(`"logIndex":"0x5"`), []byte(`"logIndex":"`+hexutil.EncodeUint64(uint64(logIndex))+`"`), 1)
	return e
}

func TestBaseReceiptSupplement(t *testing.T) {
	for _, token := range []bool{false, true} {
		name := "pair_eth"
		if token {
			name = "pair_usdc"
		}
		t.Run(name, func(t *testing.T) {
			ctx, db, _, s, _ := settlementFixture(t, name, false)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			idx, err := s.Idx(bo.Product, actor.UserID)
			if err != nil {
				t.Fatal(err)
			}
			payer, _ := crypto.GenerateKey()
			wallet := strings.ToLower(crypto.PubkeyToAddress(payer.PublicKey).Hex())
			to := common.HexToAddress("0x12345")
			asset, other, label, scope, contract := chainassets.BaseSepoliaETH, baseusdc.AssetID, "ETH", "Decimals: 18", ""
			total := new(big.Int).Lsh(big.NewInt(1), 70)
			if token {
				asset, other, label, contract = other, asset, "USDC", strings.ToLower(baseusdc.SepoliaContract)
				scope = "Contract: " + contract + "\nDecimals: 6"
				total = big.NewInt(1000000)
			}
			// All transfers share one block. Store them out of order to distinguish
			// canonical transaction positions from arrival order and log indexes.
			now := time.Now().Unix()
			amounts := []*big.Int{new(big.Int).Sub(total, big.NewInt(8765)), big.NewInt(8765), big.NewInt(8766), big.NewInt(8765), big.NewInt(8765)}
			assets := []string{asset, asset, asset, other, baseusdc.AssetID}
			id := big.NewInt(chainassets.BaseSepoliaChainID)
			var txs []*types.Transaction
			var hashes []string
			for i, n := range amounts {
				wire := &types.DynamicFeeTx{ChainID: id, Nonce: uint64(i), To: &to, Value: n, Gas: 100000, GasFeeCap: big.NewInt(1000000000), GasTipCap: big.NewInt(1)}
				if assets[i] == baseusdc.AssetID {
					target := common.HexToAddress(baseusdc.SepoliaContract)
					wire.To, wire.Value, wire.Data = &target, new(big.Int), baseusdc.TransferData(to, n)
					if i == 4 {
						wire.Data = taggedReturnUSDC(t, payer, to, strings.Repeat("b", 32), 1, now)
					}
				}
				tx, e := types.SignNewTx(payer, types.NewLondonSigner(id), wire)
				if e != nil {
					t.Fatal(e)
				}
				hashes = append(hashes, tx.Hash().Hex())
				txs = append(txs, tx)
			}
			conn := sqlx.NewSqlConnFromDB(db)
			record := func(i int) chainreceipt.Receipt {
				t.Helper()
				e := directBaseEvidenceInBlock(t, txs[i], now, hashes, i)
				req := chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, Hash: hashes[i], AssetID: assets[i], Recipient: strings.ToLower(to.Hex()), Atoms: amounts[i].String()}
				if assets[i] == baseusdc.AssetID {
					logIndex := 5 + i
					req.LogIndex = &logIndex
				}
				out, e1 := chainreceipt.NewBase(conn, transaction.New(db), &historicalBaseDeposit{hash: req.Hash, e: e}).Record(ctx, req)
				if e1 != nil {
					t.Fatal(i, e1)
				}
				return out.Receipt
			}
			second, first := record(1), record(0)
			record(2)
			record(3)
			record(4)
			a, q, _ := collectionSetup(db, first)
			q.Purpose, q.Atoms = chainreceipt.ReceiveMerchantPayment, total.String()
			if err = a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); err != nil {
				t.Fatal(err)
			}
			if _, err = a.Open(ctx, q); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1 WHERE request_key=?", q.Key)
			read := func() map[string]bo.AdminException {
				t.Helper()
				rows, _, _, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
				if err != nil {
					t.Fatal(err)
				}
				out := map[string]bo.AdminException{}
				for _, r := range rows {
					out[r.Signature] = r
				}
				return out
			}
			rows := read()
			r, next := rows[hashes[0]], rows[hashes[1]]
			if !r.CanPrepareSupplement || !next.CanPrepareSupplement || r.ReceiptMint != contract || rows[hashes[4]].CanPrepareSupplement {
				t.Fatal("receipt eligibility", r, next)
			}
			cmd := bo.ReceiptMatch{EventIdx: r.Idx, RequestIdx: r.RequestIdx, Signature: r.Signature, Reason: "verified two Base receipts"}
			reverse := cmd
			reverse.EventIdx, reverse.Signature = next.Idx, next.Signature
			if s.PrepareBaseSupplement(ctx, admin, reverse, r.Idx) == nil || s.PrepareSolSupplement(ctx, admin, cmd, next.Idx) == nil {
				t.Fatal("reversed or cross-chain pair")
			}
			for _, h := range hashes[2:] {
				if rows[h].Idx == "" || s.PrepareBaseSupplement(ctx, admin, cmd, rows[h].Idx) == nil {
					t.Fatal("wrong amount, asset or tagged payment", h)
				}
			}
			for range 2 {
				if err = s.PrepareBaseSupplement(ctx, admin, cmd, next.Idx); err != nil {
					t.Fatal(err)
				}
			}
			until := time.Now().Unix() + 300
			statement := func(action string) string {
				return fmt.Sprintf("DexWallet %s %s v1\nNetwork: base-sepolia (84532)\n%s\nAccount: %s\nWallet: %s\n", label, action, scope, idx, wallet)
			}
			sign := func(m string) string { return signSurplusETH(t, payer, m) }
			inquiry := sign(statement("supplement inquiry") + fmt.Sprintf("Read paired receipts only. No allocation, payment or fee authorization.\nValid until (Unix): %d", until))
			if _, _, err = s.ListBaseSupplements(ctx, actor, wallet, other, inquiry, until, 1); err == nil {
				t.Fatal("reused read proof")
			}
			list, _, err := s.ListBaseSupplements(ctx, actor, wallet, asset, inquiry, until, 1)
			if err != nil || len(list) != 1 || list[0].Confirmed || list[0].TotalAtoms != q.Atoms {
				t.Fatal(list, err)
			}
			v := list[0]
			text := statement("supplement") + fmt.Sprintf("Collector: %s\nMerchant: %s\nRequest: %s\nProposal: %s\nFirst: %s %s %d %s\nSecond: %s %s %d %s\nTotal atoms: %s\nApply these two receipts only. No new transfer or fee.\nValid until (Unix): %d",
				q.Recipient, r.MerchantIdx, r.RequestIdx, v.ProposalIdx, r.Idx, r.Signature, first.Event.Instruction, first.Event.Atoms, next.Idx, next.Signature, second.Event.Instruction, second.Event.Atoms, q.Atoms, until)
			confirm := func(signature string) error {
				_, e := s.ConfirmBaseSupplement(ctx, actor, r.RequestIdx, v.ProposalIdx, signature, until)
				return e
			}
			if confirm(inquiry) == nil || confirm(sign(strings.Replace(text, scope, "Decimals: 0", 1))) == nil || confirm(sign(strings.Replace(text, next.Signature, hashes[2], 1))) == nil {
				t.Fatal("substituted confirmation")
			}
			if rows = read(); len(rows) != 5 || rows[r.Signature].SupplementPartnerIdx != next.Idx {
				t.Fatal("premature attribution")
			}
			signature := sign(text)
			for range 2 {
				if err = confirm(signature); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = s.ConfirmSolSupplement(ctx, actor, r.RequestIdx, v.ProposalIdx, signature, until); err == nil {
				t.Fatal("cross-chain replay")
			}
			if rows = read(); len(rows) != 3 || rows[r.Signature].Idx != "" || rows[next.Signature].Idx != "" {
				t.Fatal("incorrect pending receipts")
			}
			line := reconciledReceipt(t, ctx, s, admin, cmd.EventIdx)
			if line.PartnerIdx == "" || !line.Amounts.Allocated.Equal(line.Amounts.Received) || !line.Amounts.Pending.IsZero() {
				t.Fatal("first receipt", line)
			}
			partner := reconciledReceipt(t, ctx, s, admin, line.PartnerIdx)
			if partner.PartnerIdx != line.EventIdx || partner.RequestIdx != line.RequestIdx || line.Amounts.Allocated.Add(partner.Amounts.Allocated).String() != q.Atoms {
				t.Fatal("supplement allocation", line, partner)
			}
			result, err := a.Find(ctx, q.Key)
			if err != nil || result.Event == nil || result.Event.Signature != r.Signature || result.Supplement == nil || result.Supplement.Signature != next.Signature || result.Supplement.Index != second.Event.Instruction {
				t.Fatal(result, err)
			}
			// Simulate a second request claiming the already paired second leg.
			// The original pair still sums exactly, so a net-difference check alone misses it.
			mustExec(t, db, `INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at,matched_event_id)
			 SELECT 'double-allocation',q.address_id,'other',q.purpose,q.beneficiary_id,q.payer_owner,q.asset_id,e.amount_atoms,q.opens_at,q.expires_at,e.id
			 FROM chain_receipt_supplement p JOIN chain_receive_request q ON q.id=p.request_id JOIN chain_transfer_event e ON e.id=p.second_event_id`)
			issues, err := s.AdminReceiptReconciliation(ctx, admin, bo.ReceiptIssues, 1)
			if err != nil || issues.IssueCount != 1 || len(issues.Items) != 1 || issues.Items[0].EventIdx != partner.EventIdx || !slices.Contains(issues.Items[0].Issues, bo.ReceiptDuplicate) {
				t.Fatal("duplicate second leg", issues, err)
			}
			var vouchers int
			if err = db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&vouchers); err != nil || vouchers != 0 {
				t.Fatal("unexpected ledger change", vouchers, err)
			}
		})
	}
}
