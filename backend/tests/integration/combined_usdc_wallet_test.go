//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	freshRefundAtoms = "30000"
	testFundingLimit = 2500000
)

// The only wallet whose ATA this fixture can close is generated here. The key
// stays outside the repository so the returned Devnet tokens remain accessible.
func (f merchantSolFixture) freshRefundWallet(t *testing.T, ctx context.Context) (ed25519.PrivateKey, func()) {
	t.Helper()
	mint, ok := chainassets.SolanaTokenMint(f.asset)
	if !ok {
		t.Fatal("expected test token")
	}
	dir := os.Getenv("DEXWALLET_TEST_NEW_WALLET_DIR")
	if dir == "" {
		t.Fatal("private Devnet key directory required")
	}
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wallet, sponsor := base58.Encode(pub), base58.Encode(f.sponsor.Public().(ed25519.PublicKey))
	file, err := os.CreateTemp(dir, "devnet-"+wallet+"-*.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(json.NewEncoder(file).Encode(private), file.Close()); err != nil {
		t.Fatal(err)
	}
	plan, err := f.chain.SolReturnTransfer(ctx, f.asset, sponsor, wallet, freshRefundAtoms)
	if err != nil || !plan.CreateATA || plan.Funding <= 0 || plan.Funding > testFundingLimit || plan.Fee > 10000 {
		t.Fatal("new wallet funding", err)
	}
	signature := ed25519.Sign(f.sponsor, plan.Message)
	req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: f.asset, Signature: base58.Encode(signature), Recipient: wallet, Atoms: freshRefundAtoms, Instruction: 1}
	t.Log("new wallet", wallet, "setup", req.Signature)
	if err = f.chain.SubmitSolana(ctx, append(append([]byte{1}, signature...), plan.Message...)); err != nil {
		t.Log("checking setup signature", err)
	}
	receipts := chainreceipt.New(sqlx.NewSqlConnFromDB(f.db), f.tx, f.chain)
	for {
		_, funding, e := receipts.RecordSolanaTokenPayout(ctx, req, sponsor, plan.Block.Blockhash, mint)
		if e == nil && funding == plan.Funding {
			break
		}
		if ctx.Err() != nil || (!errors.Is(e, chainreceipt.ErrUnconfirmed) && !errors.Is(e, chainreceipt.ErrSolanaSignatureAbsent)) {
			t.Fatal("setup receipt", funding, e)
		}
		time.Sleep(2 * time.Second)
	}
	return private, func() {
		t.Helper()
		transfer, e := solanaspl.New(wallet, sponsor, mint, freshRefundAtoms, false)
		if e != nil {
			t.Fatal(e)
		}
		block, e := f.chain.LatestSolanaBlock(ctx)
		if e != nil {
			t.Fatal(e)
		}
		// SPL CloseAccount rejects a non-empty token account. Refund the initial
		// rent to the same sponsor that just funded this new ATA.
		const closeAccount = 9
		msg := []byte{2, 1, 1, 4}
		for _, key := range []string{sponsor, wallet, transfer.SourceATA, solanaspl.Program, block.Blockhash} {
			b, e := base58.Decode(key)
			if e != nil || len(b) != 32 {
				t.Fatal("invalid fixture address")
			}
			msg = append(msg, b...)
		}
		msg = append(msg, 1, 3, 3, 2, 0, 1, 1, closeAccount)
		sig := ed25519.Sign(f.sponsor, msg)
		wire := append(append(append([]byte{2}, sig...), ed25519.Sign(private, msg)...), msg...)
		t.Log("close new empty ATA", transfer.SourceATA, base58.Encode(sig))
		if e = f.chain.SubmitSolDeposit(ctx, wire); e != nil {
			t.Log("checking original closure signature", e)
		}
		for {
			proof, e := f.chain.ReadSolanaEvidence(ctx, chainassets.SolanaDevnet, base58.Encode(sig))
			if e != nil {
				t.Fatal(e)
			}
			if string(proof.Transaction) != "null" {
				var result struct {
					Meta struct {
						Err          json.RawMessage
						PostBalances []uint64
					}
				}
				if e = json.Unmarshal(proof.Transaction, &result); e != nil || string(result.Meta.Err) != "null" || len(result.Meta.PostBalances) != 4 || result.Meta.PostBalances[2] != 0 {
					t.Fatal("new ATA still open", e)
				}
				return
			}
			time.Sleep(2 * time.Second)
		}
	}
}
