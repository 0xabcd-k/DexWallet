//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (f merchantSolFixture) releaseCombined(t *testing.T, ctx context.Context) chainassets.DepositPreview {
	t.Helper()
	q := f.reserveCombined(t, ctx)
	if _, err := f.service.ReleaseCombinedSolana(ctx, user.Actor{UserID: 1, AuthVersion: 1}, combinedTestToken, q.QuoteIdx, chainassets.SolanaDevnetSOL); err != nil {
		t.Fatal(err)
	}
	return q
}

// An independent wallet transfer has one signature and an order memo. Its amount,
// fee payer and signature differ from the terminated platform-sponsored order.
func lateWalletTransfer(t *testing.T, payer ed25519.PrivateKey, q chainassets.DepositPreview, block chainassets.SolanaBlock, n uint64) ([]byte, string) {
	t.Helper()
	msg := []byte{1, 0, 2, 4}
	msg = append(msg, payer.Public().(ed25519.PublicKey)...)
	for _, key := range []string{q.Recipient, solanaspl.SystemProgram, solanaspl.MemoProgram, block.Blockhash} {
		raw, e := base58.Decode(key)
		if e != nil || len(raw) != 32 {
			t.Fatal("invalid public key", key)
		}
		msg = append(msg, raw...)
	}
	msg = append(msg, 2, 2, 2, 0, 1, 12)
	msg = binary.LittleEndian.AppendUint32(msg, 2)
	msg = binary.LittleEndian.AppendUint64(msg, n)
	memo := "dexwallet:merchant:" + q.MerchantOrderIdx + ":" + q.QuoteIdx
	msg = append(msg, 3, 0, byte(len(memo)))
	msg = append(msg, memo...)
	sig := ed25519.Sign(payer, msg)
	return append(append([]byte{1}, sig...), msg...), base58.Encode(sig)
}

func TestCombinedSolLateReturnDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_SOL_RETURN") != "1" {
		t.Skip("requires dedicated Devnet wallets")
	}
	withMerchantSolFixture(t, true, false, chainassets.SolanaDevnetSOL, "_refund", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		q := f.releaseCombined(t, ctx)
		// Finalized Solana block times have second precision, and can lag the local clock.
		time.Sleep(6 * time.Second)
		block, err := f.chain.LatestSolanaBlock(ctx)
		if err != nil {
			t.Fatal(err)
		}
		wire, sig := lateWalletTransfer(t, f.payer, q, block, 100000)
		t.Logf("incoming %s to collector %s, expected original wallet %s", sig, q.Recipient, q.WalletAddress)
		if err = f.chain.SubmitSolana(ctx, wire); err != nil {
			t.Logf("send result: %v; observing original signature", err)
		}
		conn := sqlx.NewSqlConnFromDB(f.db)
		receipts := chainreceipt.New(conn, f.tx, f.chain)
		req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: chainassets.SolanaDevnetSOL, Signature: sig, Recipient: q.Recipient, Atoms: "100000"}
		for {
			receipt, e := receipts.Record(ctx, req)
			if e == nil {
				t.Logf("incoming finalized at slot %d", receipt.Receipt.Transaction.Slot)
				break
			}
			if !errors.Is(e, chainreceipt.ErrUnconfirmed) || ctx.Err() != nil {
				t.Fatal(e)
			}
			time.Sleep(2 * time.Second)
		}
		k := solreturn.Key{Signature: sig}
		service := f.service.CombinedSolReturns()
		r, err := service.Find(ctx, k)
		if err != nil || r.Eligibility != bm.CombinedReturnVerified {
			t.Fatal("eligibility", r.Eligibility, err)
		}
		if _, err = service.Review(ctx, k, bm.CombinedReturnPlatform, "devnet-fixture", "Platform requested the independent transfer for the test"); err != nil {
			t.Fatal(err)
		}
		r, err = service.Sign(ctx, f.chain, k, f.sponsor, 10000)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("signed return", r.PayoutSignature.String)
		for {
			r, err = service.Step(ctx, f.chain, k)
			if err == nil && r.ReturnedAt.Valid {
				break
			}
			if (err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown)) || ctx.Err() != nil {
				t.Fatal("recover", err, ctx.Err())
			}
			time.Sleep(2 * time.Second)
		}
		t.Logf("returned %s lamports, fee %d lamports, USD charged %s", r.Atoms, r.PaidFeeLamports.Int64, r.ChargedUsd.Decimal.StringFixed(2))
		if again, e := service.Step(ctx, f.chain, k); e != nil || again.PayoutId != r.PayoutId || !again.ReturnedAt.Valid || !again.ChargedUsd.Decimal.IsZero() {
			t.Fatal("repeat settlement", e)
		}
	})
}
