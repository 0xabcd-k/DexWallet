package chainreceipt

import (
	"encoding/json"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/xssnick/tonutils-go/ton/jetton"
)

// Recheck the final recipient transaction and its parent. For Jettons the
// amount belongs to the token transfer, never to its attached TON message.
func directTONTransferTime(q *model.ChainReceiveRequest, route, feePayer, hash string, height int64, raw string, event Event) (int64, bool) {
	const network = chainassets.TONTestnet
	// TON records the recipient transaction cost against the receiving account.
	if feePayer != event.RecipientAccount || !validReceiveAtoms(network, q.AssetId, q.AmountAtoms) || !chainassets.IsTONWithdrawalAsset(event.AssetID) {
		return 0, false
	}
	var proof chainassets.TONEvidence
	if json.Unmarshal([]byte(raw), &proof) != nil {
		return 0, false
	}
	asset := chainassets.Asset{ID: event.AssetID, Origin: chainassets.Native, Decimals: 9}
	if event.AssetID == chainassets.TONDepositTestUSDT {
		asset.Origin, asset.Contract, asset.Decimals = chainassets.TestFixture, chainassets.TONDepositTestMaster, 6
	}
	r := TONRequest{Network: network, Hash: hash, AssetID: event.AssetID, Recipient: event.RecipientOwner, Atoms: event.Atoms}
	receipt, err := verifyTON(r, asset, proof)
	if err != nil || receipt.Transaction.Slot != height || receipt.Event != event {
		return 0, false
	}
	recv, err := tonOneTransaction(proof.Transaction)
	if err != nil || recv.Now <= 0 {
		return 0, false
	}
	parent, err := tonOneTransaction(proof.Parent)
	if err != nil {
		return 0, false
	}
	if event.Kind == TONIncoming {
		// A wallet executing a relayed authorization has an internal input.
		if parent.In.Source != "" {
			return 0, false
		}
	} else {
		// Direct Jetton payments return excess TON to the payer. Sponsored
		// payments route the excess to the platform, even with an empty memo.
		body, err := tonBody(parent.In)
		var sent jetton.TransferPayload
		if err != nil || tonPayload(body, &sent) != nil || sent.CustomPayload != nil {
			return 0, false
		}
		response, err := tonParsedAddress(network, sent.ResponseDestination)
		if err != nil || response != q.PayerOwner {
			return 0, false
		}
	}
	payload, err := tonForwardedBody(event.Kind, recv, proof.Parent)
	if err != nil {
		return 0, false
	}
	if route == TONMemo {
		memo, err := tonPaymentComment(payload)
		return recv.Now, err == nil && memo == q.PaymentReference
	}
	return recv.Now, route == SingleUseAddress && q.PaymentReference == "" && payload.BitsSize() == 0 && payload.RefsNum() == 0
}

// MC seqno alone cannot order two payments to one wallet in the same block.
// Compare the recipient account's logical times, not a sender or indexer clock.
func orderedTONReceipts(first, second string) bool {
	read := func(raw string) (tonTransaction, error) {
		var e struct{ Transaction json.RawMessage }
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			return tonTransaction{}, err
		}
		return tonOneTransaction(e.Transaction)
	}
	a, err := read(first)
	if err != nil || a.In == nil {
		return false
	}
	b, err := read(second)
	if err != nil || b.In == nil {
		return false
	}
	x, err1 := tonNumber(a.LT, 64, true)
	y, err2 := tonNumber(b.LT, 64, true)
	from, e1 := tonAddress(chainassets.TONTestnet, a.Account)
	to, e2 := tonAddress(chainassets.TONTestnet, b.Account)
	in1, e3 := tonHash(a.In.Hash)
	in2, e4 := tonHash(b.In.Hash)
	return err1 == nil && err2 == nil && x.Cmp(y) < 0 && e1 == nil && e2 == nil && from == to && e3 == nil && e4 == nil && in1 != in2
}
