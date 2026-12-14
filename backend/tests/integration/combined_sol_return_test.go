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
	if _, err := f.service.ReleaseCombinedSolana(ctx, user.Actor{UserID: 1, AuthVersion: 1}, combinedTestToken, q.QuoteIdx, f.asset); err != nil {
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
	testLateReturnDevnet(t, chainassets.SolanaDevnetSOL, false)
}

func TestCombinedUSDCLateReturnDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_USDC_RETURN") != "1" {
		t.Skip("requires pre-funded Devnet payer, collection wallet and sponsor")
	}
	testLateReturnDevnet(t, chainassets.SolanaDevnetUSDC, false)
}

func TestCombinedUSDCReopenDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_USDC_REOPEN") != "1" {
		t.Skip("requires dedicated Devnet wallets and a private test key directory")
	}
	testLateReturnDevnet(t, chainassets.SolanaDevnetUSDC, true)
}

func TestCombinedTestUSDTLateReturnDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_TEST_USDT_RETURN") != "1" {
		t.Skip("requires independent Devnet test USDT transfer and refund")
	}
	testLateReturnDevnet(t, merchantTestUSDT, false)
}

func TestCombinedTestUSDTReopenDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_TEST_USDT_REOPEN") != "1" {
		t.Skip("requires disposable Devnet test USDT account")
	}
	testLateReturnDevnet(t, merchantTestUSDT, true)
}

func testLateReturnDevnet(t *testing.T, asset string, reopen bool) {
	t.Helper()
	suffix := "_refund"
	if reopen {
		suffix = "_reopen"
	}
	withMerchantSolFixture(t, true, false, asset, suffix, func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		var closeEmpty func()
		if reopen {
			f.payer, closeEmpty = f.freshRefundWallet(t, ctx)
			defer clear(f.payer)
		}
		q := f.releaseCombined(t, ctx)
		// Finalized Solana block times have second precision, and can lag the local clock.
		time.Sleep(6 * time.Second)
		block, err := f.chain.LatestSolanaBlock(ctx)
		if err != nil {
			t.Fatal(err)
		}
		submit := f.chain.SubmitSolana
		var wire []byte
		var sig string
		atoms := "100000"
		if mint, token := chainassets.SolanaTokenMint(asset); token {
			atoms = "10000"
			if reopen {
				atoms = freshRefundAtoms
			}
			submit = f.chain.SubmitSolDeposit
			if q.AccountFunding != "0" {
				t.Fatal("dedicated collection ATA required")
			}
			plan, err := f.chain.SolReturnTransfer(ctx, asset, q.FeePayer, q.WalletAddress, atoms)
			if err != nil || plan.CreateATA || plan.Fee > 10000 {
				t.Fatal("refund preflight", err)
			}
			// A separate transfer to the same collector, independently sponsored
			// for this test. Never submit the original checkout message.
			tr, err := solanaspl.New(q.WalletAddress, q.Recipient, mint, atoms, false)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := tr.SponsoredMemoMessage(block.Blockhash, q.FeePayer, "dexwallet:merchant:"+q.MerchantOrderIdx+":"+q.QuoteIdx)
			if err != nil {
				t.Fatal(err)
			}
			sponsor := ed25519.Sign(f.sponsor, msg)
			sig = base58.Encode(sponsor)
			wire = append(append(append([]byte{2}, sponsor...), ed25519.Sign(f.payer, msg)...), msg...)
		} else {
			wire, sig = lateWalletTransfer(t, f.payer, q, block, 100000)
		}
		t.Logf("incoming %s to collector %s, original wallet %s quote=%s", sig, q.Recipient, q.WalletAddress, q.QuoteIdx)
		if err = submit(ctx, wire); err != nil {
			t.Logf("send result: %v; observing original signature", err)
		}
		conn := sqlx.NewSqlConnFromDB(f.db)
		receipts := chainreceipt.New(conn, f.tx, f.chain)
		req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: asset, Signature: sig, Recipient: q.Recipient, Atoms: atoms}
		for {
			receipt, e := receipts.Record(ctx, req)
			if e == nil {
				t.Logf("incoming finalized at slot %d", receipt.Receipt.Transaction.Slot)
				break
			}
			if (!errors.Is(e, chainreceipt.ErrUnconfirmed) && !errors.Is(e, chainreceipt.ErrSolanaSignatureAbsent)) || ctx.Err() != nil {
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
		limits := solreturn.Limits{Fee: 10000}
		if reopen {
			closeEmpty()
			if _, err = service.Review(ctx, k, bm.CombinedReturnPayer, "devnet-fixture", "Simulated payer transfer and closure of the new test ATA"); err != nil {
				t.Fatal(err)
			}
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			quote, e := service.Quote(ctx, f.chain, actor, combinedTestToken, k)
			if e != nil || quote.FundingCapLamports <= 0 || quote.FundingCapLamports > testFundingLimit {
				t.Fatal("unexpected reopening cost", e, quote.FundingCapLamports)
			}
			limits.Funding = quote.FundingCapLamports
			if _, e = service.Authorize(ctx, f.users, actor, combinedTestToken, k, quote.FeeQuoteIdx.String, quote.FeeCapUsd.Decimal.StringFixed(2), quote.FundingCapUsd.StringFixed(2), solreturn.Cumulative); e != nil {
				t.Fatal(e)
			}
		} else if _, err = service.Review(ctx, k, bm.CombinedReturnPlatform, "devnet-fixture", "Platform requested the independent transfer for the test"); err != nil {
			t.Fatal(err)
		}
		r, err = service.Sign(ctx, f.chain, k, f.sponsor, limits)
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
		t.Logf("returned %s atoms %s, fee %d lamports, USD charged %s", r.Atoms, asset, r.PaidFeeLamports.Int64, r.ChargedUsd.Decimal.StringFixed(2))
		t.Logf("reopened with %d lamports, storage charged %s USD", r.Funded.Int64, r.ChargedFundingUsd.StringFixed(2))
		var correct bool
		if err = f.db.QueryRow(`SELECT balance=1-? AND held_balance=0 AND NOT EXISTS(SELECT 1 FROM merchant_payable)
            AND NOT EXISTS(SELECT 1 FROM event_outbox WHERE kind='merchant.sol_paid') FROM user_account WHERE user_id=1 AND kind='usd_balance'`, r.ChargedFundingUsd).Scan(&correct); err != nil || !correct || r.Funded.Int64 != limits.Funding || r.Atoms != atoms || !r.ChargedFundingUsd.Equal(r.FundingCapUsd) {
			t.Fatal("unexpected settlement", err)
		}
		if again, e := service.Step(ctx, f.chain, k); e != nil || again.PayoutId != r.PayoutId || !again.ReturnedAt.Valid || !again.ChargedUsd.Decimal.IsZero() {
			t.Fatal("repeat settlement", e)
		}
	})
}
