package backoffice

import (
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
)

func TestUnderpaymentRefundScope(t *testing.T) {
	const sol, eth = chainassets.SolanaDevnetSOL, chainassets.BaseSepoliaETH
	s := Service{localPaymentsEnabled: true, solUnappliedRefunds: true,
		shortRefundAssets: []string{eth, chainassets.TRONNileTRX}}
	if !s.unappliedRefundEnabled(sol, chainreceipt.RefundLate) || s.unappliedRefundEnabled(sol, chainreceipt.RefundUnderpaid) {
		t.Fatal("existing SOL refunds must not enable short payments")
	}
	if !s.unappliedRefundEnabled(eth, chainreceipt.RefundUnderpaid) || s.unappliedRefundEnabled(eth, chainreceipt.RefundDuplicate) {
		t.Fatal("ETH underpayment approval cannot authorize duplicate refunds")
	}
	if s.unappliedRefundEnabled(chainassets.TRONNileTRX, chainreceipt.RefundUnderpaid) {
		t.Fatal("unsupported merchant asset enabled")
	}
	s.localPaymentsEnabled = false
	if s.unappliedRefundEnabled(eth, chainreceipt.RefundUnderpaid) {
		t.Fatal("non-local underpayment refund enabled")
	}
}
