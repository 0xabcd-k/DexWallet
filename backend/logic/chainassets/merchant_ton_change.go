package chainassets

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/tonnative"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/tlb"
)

type tonMerchantChange struct {
	budget decimal.Decimal
}

// The payment may return up to its entire network budget. Simulate this largest
// return to the original W5. At execution the exact change still needs a fresh
// simulation against the remaining grant; it can never be reduced to pay gas.
func (s *Service) estimateTONMerchantChange(ctx context.Context, n Network, ep Endpoint, platform, payer tonW5Account, change decimal.Decimal, head time.Time, storageAllowance decimal.Decimal) (tonMerchantChange, error) {
	var empty tonMerchantChange
	sent := change
	for range maxTONFeeSimulations {
		action := tonnative.Transfer(payer.addr, sent.Shift(9).BigInt())
		payload, err := tonW5Payload(platform.seqno, tonW5SignedExternal, uint32(head.Add(tonRelayValidity).Unix()), action)
		if err != nil {
			return empty, err
		}
		body := tonSignedBody(payload, make([]byte, ed25519.SignatureSize))
		external, err := tlb.ToCell(&tlb.ExternalMessage{DstAddr: platform.addr, Body: body})
		if err != nil {
			return empty, err
		}
		trace, err := s.emulateTONDeposit(ctx, n, ep, tonDepositMessage{external: external})
		if err != nil {
			return empty, err
		}
		fees, err := trace.withdrawalFees(external, platform.addr, payer.addr, "active", sent, head)
		if err != nil {
			return empty, err
		}
		if sent.Add(fees.sender).GreaterThan(platform.balance) {
			return empty, fmt.Errorf("platform W5 balance insufficient for change")
		}
		next := change.Add(fees.recipient)
		if sent.Equal(next) {
			return tonMerchantChange{budget: fees.sender.Sub(fees.storage).Add(fees.recipient).Add(storageAllowance)}, nil
		}
		sent = next
	}
	return empty, fmt.Errorf("TON return does not preserve full change after recipient costs")
}
