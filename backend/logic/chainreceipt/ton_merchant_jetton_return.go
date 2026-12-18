package chainreceipt

import (
	"context"
	"errors"
	"math/big"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// The caller rebuilds the original external message from the stored W5 signature.
// Only an empty dispatch lookup permits broadcasting the same signed bytes.
func VerifyTONMerchantJettonReturn(ctx context.Context, src interface {
	ReadTONJettonWalletHistory(context.Context, string, uint64, uint64, int64) (*chainassets.TONJettonWalletHistory, error)
}, q chainassets.DepositPreview, p chainassets.TONMerchantReturn, hash string, e *chainassets.TONEvidence) (TONJettonWithdrawalCost, error) {
	var zero TONJettonWithdrawalCost
	relay, err := q.TONRelay(nil, nil)
	if err != nil {
		return zero, err
	}
	query, err := p.JettonQuery(q)
	if err != nil || relay.Jetton == nil || q.MerchantOrderIdx == "" || p.JettonAtoms <= 0 || p.SentNano != chainassets.TONJettonTransferNano {
		return zero, ErrInvalidRequest
	}
	r := TONJettonSentRequest{TONSentRequest: TONSentRequest{Sender: relay.Recipient, Recipient: relay.Sender, BodyHash: hash, Atoms: strconv.FormatInt(p.JettonAtoms, 10)}, AssetID: q.AssetID, Master: chainassets.TONDepositTestMaster, Wallet: relay.Jetton.ReceiverWallet, AttachTON: strconv.FormatInt(p.SentNano, 10), ForwardTON: "1", QueryID: strconv.FormatUint(query, 10)}
	if len(e.Dispatch) == 0 {
		_, err := tonOneTransaction(e.Parent)
		if errors.Is(err, ErrUnconfirmed) && nullOrAbsent(e.Trace) && nullOrAbsent(e.Transaction) {
			return zero, ErrTONDispatchAbsent
		}
		if err != nil && !errors.Is(err, ErrUnconfirmed) {
			return zero, err
		}
		return zero, ErrConflict
	}
	root, err := tonOneTransaction(e.Dispatch)
	if err != nil {
		return zero, err
	}
	if root.Out != nil && len(*root.Out) == 0 && nullOrAbsent(e.Parent) && nullOrAbsent(e.Trace) {
		// A skipped W5 send spent no Jettons. Verify the exact signed body,
		// sequence transition and whether the platform could cover the attachment.
		skip := *e
		skip.Parent, skip.Dispatch = e.Dispatch, nil
		request := r.TONSentRequest
		request.Atoms = r.AttachTON
		_, err := VerifyTONMerchantReturnAttempt(request, skip, q, p)
		return zero, err
	}
	_, cost, _, err := verifyJettonWithdrawal(r, *e)
	var gap *jettonRefundHistoryNeeded
	if errors.As(err, &gap) && src != nil {
		e.JettonHistory, err = src.ReadTONJettonWalletHistory(ctx, r.Wallet, gap.start, gap.end, gap.mcBefore)
		if err != nil {
			return zero, err
		}
		_, cost, _, err = verifyJettonWithdrawal(r, *e)
	}
	var rejected *TONWithdrawalFailure
	if errors.As(err, &rejected) {
		f := rejected.Facts()
		net, e1 := tonNumber(f.FeeNano, 120, false)
		storage, e2 := tonNumber(f.StorageNano, 120, false)
		if e1 != nil || e2 != nil {
			return zero, ErrConflict
		}
		total := new(big.Int).Add(net, storage)
		if !total.IsInt64() {
			return zero, ErrConflict
		}
		return zero, &TONMerchantReturnNotSent{SenderTx: f.SenderTx, FeeNano: total.Int64(), StorageNano: storage.Int64(), PlatformShortfall: f.PlatformShortfall}
	}
	return cost, err
}
