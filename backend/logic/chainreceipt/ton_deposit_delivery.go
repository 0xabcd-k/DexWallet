package chainreceipt

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

type TONDepositDeliveryStatus string

const (
	TONDeliveryPending  TONDepositDeliveryStatus = "pending"
	TONDeliveryReceived TONDepositDeliveryStatus = "received"
)

type TONDepositDelivery struct {
	PayerTx     string                   `json:"payerTx"`
	Status      TONDepositDeliveryStatus `json:"status"`
	ReceiveTx   string                   `json:"receiveTx,omitempty"`
	MasterSeqno int64                    `json:"masterchainSeqno,omitempty"`
	AssetID     string                   `json:"assetId,omitempty"`
	Atoms       string                   `json:"amountAtoms,omitempty"`
}

type TONDepositAudit struct {
	chainassets.TONAuthorizationAudit
	Deliveries []TONDepositDelivery `json:"deliveries,omitempty"`
}

// AuditTONDeposit follows forwarded payments through final receipt. The audit
// is read-only: fee recovery and USD credit require the original settlement rules.
func AuditTONDeposit(ctx context.Context, node *chainassets.Service, q chainassets.DepositPreview, signature, orderSig string) (TONDepositAudit, error) {
	var result TONDepositAudit
	r, err := q.BindTONDeposit(signature, orderSig)
	if err != nil {
		return result, err
	}
	result.TONAuthorizationAudit, err = node.AuditTONPayerHistory(ctx, r, q.QuotedAt)
	if err != nil {
		return result, err
	}
	for _, m := range result.Matches {
		if !m.PaymentForwarded {
			continue
		}
		e, err := node.ReadTONDepositDeliveryEvidence(ctx, m.PayerTx, r)
		if err != nil {
			return result, err
		}
		d, err := verifyTONDepositDelivery(r, m, e)
		if err != nil && !errors.Is(err, ErrUnconfirmed) && !errors.Is(err, ErrExecutionFailed) {
			return result, err
		}
		result.Deliveries = append(result.Deliveries, d)
	}
	return result, nil
}

func verifyTONDepositDelivery(r chainassets.TONDepositRelay, match chainassets.TONAuthorizationMatch, e chainassets.TONEvidence) (TONDepositDelivery, error) {
	d := TONDepositDelivery{PayerTx: match.PayerTx, Status: TONDeliveryPending}
	if !match.PaymentForwarded || match.PaymentMessageHash == "" {
		return d, ErrInvalidRequest
	}
	if len(e.Transaction) == 0 || len(e.Parent) == 0 || len(e.Block) == 0 {
		return d, ErrUnconfirmed
	}
	payerRaw := e.Parent
	asset := chainassets.Asset{ID: chainassets.TONTestnetNative, Origin: chainassets.Native, Decimals: 9}
	if r.Jetton != nil {
		if len(e.Dispatch) == 0 || len(e.Wallet) == 0 || len(e.SenderWallet) == 0 {
			return d, ErrUnconfirmed
		}
		payerRaw = e.Dispatch
		asset = chainassets.Asset{ID: chainassets.TONDepositTestUSDT, Contract: chainassets.TONDepositTestMaster, Origin: chainassets.TestFixture, Decimals: 6}
	}
	const network = chainassets.TONTestnet
	payer, err := tonOneTransaction(payerRaw)
	if err != nil {
		return d, err
	}
	if err = normalizeTONTransaction(network, &payer, false); err != nil {
		return d, err
	}
	if payer.Hash != match.PayerTx || payer.Account != r.Sender || payer.In.Source != match.RelayAddress || payer.In.Content.Hash != r.AuthHash || !isFalse(payer.In.Bounced) || len(*payer.Out) != 1 || (*payer.Out)[0].Hash != match.PaymentMessageHash {
		return d, bad("payer transaction differs from audited authorization or outgoing message")
	}
	if err = tonSuccessful(payer); err != nil {
		return d, err
	}
	tx, err := tonOneTransaction(e.Transaction)
	if err != nil {
		return d, err
	}
	if err = normalizeTONTransaction(network, &tx, false); err != nil {
		return d, err
	}
	if j := r.Jetton; j != nil {
		sender, err := tonOneTransaction(e.Parent)
		if err != nil {
			return d, err
		}
		if err = normalizeTONTransaction(network, &sender, false); err != nil {
			return d, err
		}
		wallet, err := tonDerivedWallet(e.SenderWallet, network)
		if err != nil {
			return d, err
		}
		if wallet != j.SenderWallet || sender.Account != j.SenderWallet || sender.EndStatus != "active" || !tonRelayChild(payer, sender, true) || sender.In.Content.Hash != j.PaymentHash || len(*sender.Out) != 1 || tx.Account != j.ReceiverWallet || tx.EndStatus != "active" || !tonRelayChild(sender, tx, true) || tx.In.Content.Hash != j.InternalHash {
			return d, bad("Jetton receipt is disconnected from the audited transfer")
		}
		if tx.In.Init != nil {
			init, err := tonCell(tx.In.Init.Body)
			h, he := tonHash(tx.In.Init.Hash)
			if err != nil || he != nil || h != strings.TrimPrefix(j.ReceiverWallet, "0:") || hex.EncodeToString(init.Hash()) != h {
				return d, bad("unexpected Jetton receipt initialization")
			}
		}
	} else if !tonRelayChild(payer, tx, false) {
		return d, bad("TON receipt is disconnected from the audited transfer")
	}
	receipt, err := verifyTON(TONRequest{Network: network, Hash: tx.Hash, AssetID: asset.ID, Recipient: r.Recipient, Atoms: r.Atoms.String()}, asset, e)
	if err != nil {
		return d, err
	}
	if receipt.Event.SourceOwner != r.Sender {
		return d, bad("unexpected deposit payer")
	}
	d.Status = TONDeliveryReceived
	d.ReceiveTx, d.MasterSeqno = receipt.Transaction.Signature, receipt.Transaction.Slot
	d.AssetID, d.Atoms = receipt.Event.AssetID, receipt.Event.Atoms
	return d, nil
}
