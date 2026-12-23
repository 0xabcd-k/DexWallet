package backoffice

import (
	"fmt"
	"math"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/shopspring/decimal"
)

// Empty pricing preserves the original native SOL statement and unit.
type SurplusPricing struct {
	SOLUSD, USDCUSD string
	Funding         int64
}

func (p SurplusPricing) cost(asset string, lamports int64) (int64, error) {
	if lamports < 0 || p.Funding < 0 {
		return 0, chainsend.ErrSolanaIntent
	}
	if asset == chainassets.SolanaDevnetSOL && p == (SurplusPricing{}) {
		return lamports, nil
	}
	sol, e1 := decimal.NewFromString(p.SOLUSD)
	usdc, e2 := decimal.NewFromString(p.USDCUSD)
	if asset != chainassets.SolanaDevnetUSDC || e1 != nil || e2 != nil || !sol.IsPositive() || !usdc.IsPositive() ||
		sol.String() != p.SOLUSD || usdc.String() != p.USDCUSD {
		return 0, chainsend.ErrSolanaIntent
	}
	// 10^6 USDC atoms per coin and 10^9 lamports per SOL. Floor once
	// per fee component without an intermediate USD-cent rounding.
	atoms, _ := decimal.New(lamports, -3).Mul(sol).QuoRem(usdc, 0)
	n := atoms.BigInt()
	if !n.IsInt64() {
		return 0, chainassets.ErrSurplusTooSmall
	}
	return n.Int64(), nil
}

// TotalCap includes previously charged attempts. The recoverable ATA
// reserve has a separate cap and can only be charged on delivery.
func surplusTerms(v SurplusView, sender string, fee, until int64, p SurplusPricing) (SurplusQuote, error) {
	q := SurplusQuote{SurplusView: v, Sponsor: sender, NetworkFee: fee, ValidUntil: until, SurplusPricing: p}
	remaining, err := remainingAtoms(v.Excess, 0, v.ChargedAtoms)
	if err != nil || remaining != v.Pending || fee <= 0 || sender == v.Wallet || v.Responsibility != SurplusPayer && v.Responsibility != SurplusPlatform {
		return q, chainsend.ErrSolanaIntent
	}
	charge, err := p.cost(v.Asset, fee)
	if err != nil {
		return q, err
	}
	funding, err := p.cost(v.Asset, p.Funding)
	if err != nil {
		return q, err
	}
	if v.Responsibility == SurplusPlatform {
		charge, funding = 0, 0
	}
	if math.MaxInt64-charge < v.ChargedAtoms || math.MaxInt64-charge-v.ChargedAtoms < funding {
		return q, chainassets.ErrSurplusTooSmall
	}
	q.Net, err = remainingAtoms(v.Pending, 0, charge+funding)
	if err != nil || q.Net == "0" {
		return q, chainassets.ErrSurplusTooSmall
	}
	q.TotalCap = v.ChargedAtoms + charge
	q.FundingCap = funding
	return q, nil
}

func attemptPricing(a model.ChainSolSurplusAttempt) SurplusPricing {
	return SurplusPricing{SOLUSD: a.SolUsd, USDCUSD: a.UsdcUsd, Funding: a.QuotedFunding}
}

func surplusCharge(a model.ChainSolSurplusAttempt, asset, fault string, actual, funded int64) (int64, error) {
	if fault != SurplusPayer {
		return 0, nil
	}
	p := attemptPricing(a)
	gas, err := p.cost(asset, min(actual, a.QuotedFee))
	if err != nil {
		return 0, err
	}
	storage, err := p.cost(asset, min(funded, p.Funding))
	if err != nil {
		return 0, err
	}
	gas = min(gas, a.FeeCap-a.PriorCharge)
	if gas < 0 || storage > math.MaxInt64-gas {
		return 0, chainsend.ErrSolanaIntent
	}
	return gas + storage, nil
}

func (q SurplusQuote) usdcMessage() string {
	return fmt.Sprintf("DexWallet USDC surplus refund v1\nNetwork: solana-devnet\nMint: %s\nIncoming: %s/%d\nCollector: %s\nRefund wallet: %s\nSponsor: %s\nPrevious refund: %s\nResponsibility: %s\nSOL/USD: %s\nUSDC/USD: %s\nOriginal excess (USDC atoms): %s\nPending (USDC atoms): %s\nAlready charged (USDC atoms): %d\nNetwork fee (lamports): %d\nCumulative payer gas cap including failed attempts (USDC atoms): %d\nATA funding (lamports): %d\nSeparate payer ATA cap (USDC atoms): %d\nNet refund (USDC atoms): %s\nValid until (Unix): %d",
		chainassets.DevnetUSDCMint, q.Incoming.Signature, q.Incoming.Instruction, q.Collector, q.Wallet, q.Sponsor, q.Outgoing, q.Responsibility, q.SOLUSD, q.USDCUSD, q.Excess, q.Pending, q.ChargedAtoms, q.NetworkFee, q.TotalCap, q.Funding, q.FundingCap, q.Net, q.ValidUntil)
}
