// Package tonnative builds the Testnet platform wallet's V4R2 transfer.
package tonnative

import (
	"math/big"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/ton/jetton"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

func Transfer(to *address.Address, nano *big.Int) *tlb.InternalMessage {
	return &tlb.InternalMessage{IHRDisabled: true, DstAddr: to, Amount: tlb.FromNanoTON(nano), Body: cell.BeginCell().EndCell()}
}

func Payload(subwallet, validUntil, seqno uint32, internal *tlb.InternalMessage) (*cell.Cell, error) {
	msg, err := tlb.ToCell(internal)
	if err != nil {
		return nil, err
	}
	const transferOperation = 0
	return cell.BeginCell().
		MustStoreUInt(uint64(subwallet), 32).
		MustStoreUInt(uint64(validUntil), 32).
		MustStoreUInt(uint64(seqno), 32).
		MustStoreUInt(transferOperation, 8).
		MustStoreUInt(wallet.PayGasSeparately|wallet.IgnoreErrors, 8).
		MustStoreRef(msg).EndCell(), nil
}

func Envelope(sender *address.Address, payload *cell.Cell, signature []byte) (*cell.Cell, *cell.Cell, error) {
	signed := cell.BeginCell().MustStoreSlice(signature, 512).MustStoreBuilder(payload.ToBuilder()).EndCell()
	external, err := tlb.ToCell(&tlb.ExternalMessage{DstAddr: sender, Body: signed})
	return external, signed, err
}

// Set the query ID explicitly so quote, signature and recovery use the same transfer layout.
func JettonTransfer(target, recipient, response *address.Address, atoms, attached, forward *big.Int, query uint64) (*tlb.InternalMessage, error) {
	body, err := tlb.ToCell(jetton.TransferPayload{QueryID: query, Amount: tlb.FromNanoTON(atoms), Destination: recipient, ResponseDestination: response, ForwardTONAmount: tlb.FromNanoTON(forward), ForwardPayload: cell.BeginCell().EndCell()})
	if err != nil {
		return nil, err
	}
	return &tlb.InternalMessage{IHRDisabled: true, Bounce: true, DstAddr: target, Amount: tlb.FromNanoTON(attached), Body: body}, nil
}
