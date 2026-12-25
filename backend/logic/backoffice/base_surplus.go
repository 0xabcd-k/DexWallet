package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/ethereum/go-ethereum/accounts"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type BaseSurplusAccess struct {
	Asset, Wallet, Signature string
	Until                    int64
}

func (a BaseSurplusAccess) assetID() string {
	if a.Asset == "" {
		return chainassets.BaseSepoliaETH
	}
	return a.Asset
}

func (a BaseSurplusAccess) Message(userIdx string) string {
	if a.Asset == baseusdc.AssetID {
		return fmt.Sprintf("DexWallet USDC surplus inquiry v1\nNetwork: base-sepolia (%d)\nContract: %s\nAccount: %s\nWallet: %s\nRead refunds and request quotes only. No payment or fee authorization.\nValid until (Unix): %d", chainassets.BaseSepoliaChainID, strings.ToLower(baseusdc.SepoliaContract), userIdx, a.Wallet, a.Until)
	}
	return fmt.Sprintf("DexWallet ETH surplus inquiry v1\nNetwork: base-sepolia (%d)\nAccount: %s\nWallet: %s\nRead refunds and request quotes only. No payment or fee authorization.\nValid until (Unix): %d", chainassets.BaseSepoliaChainID, userIdx, a.Wallet, a.Until)
}

func verifyBaseSurplus(wallet, message, signature string) bool {
	if len(signature) != 132 || !common.IsHexAddress(wallet) || common.HexToAddress(wallet) == (common.Address{}) {
		return false
	}
	sig, e := hexutil.Decode(signature)
	if e != nil || (sig[64] != 27 && sig[64] != 28) {
		return false
	}
	sig[64] -= 27
	if !crypto.ValidateSignatureValues(sig[64], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:64]), true) {
		return false
	}
	pub, e := crypto.SigToPub(accounts.TextHash([]byte(message)), sig)
	return e == nil && strings.ToLower(crypto.PubkeyToAddress(*pub).Hex()) == wallet
}

type BaseSurplus struct {
	ReturnKind              string `db:"return_kind"`
	ExecutionEnabled        bool   `db:"-"`
	Asset                   string `db:"asset_id"`
	Contract                string `db:"mint"`
	LogIndex                int64  `db:"instruction_index"`
	ETHUSD                  string `db:"eth_usd"`
	USDCUSD                 string `db:"usdc_usd"`
	BudgetAtoms             string `db:"-"`
	EventIdx                string `db:"-"`
	Incoming                string `db:"signature"`
	Wallet                  string `db:"source_owner"`
	Collector               string `db:"recipient_owner"`
	State                   string `db:"return_state"`
	Responsibility          string `db:"fault"`
	ExcessAtoms             string `db:"excess_atoms"`
	PendingAtoms            string `db:"pending"`
	ChargedAtoms            string `db:"charged"`
	Outgoing                string `db:"outgoing"`
	SentAtoms               string `db:"sent"`
	LastFeeWei              string `db:"last_fee"`
	QuoteIdx                string `db:"quote_idx"`
	Sponsor                 string `db:"sponsor"`
	BudgetWei               string `db:"budget_wei"`
	ValidUntil              int64  `db:"valid_until"`
	NetAtoms, TotalCapAtoms string `db:"-"`
	Event                   int64  `db:"event_id" json:"-"`
	Previous                int64  `db:"previous_id" json:"-"`
}

func (v BaseSurplus) Message() string {
	kind, amount := refundStatementLabels(v.ReturnKind)
	if v.Asset == baseusdc.AssetID {
		return fmt.Sprintf(`DexWallet USDC %s refund v1
Network: base-sepolia (%d)
Contract: %s
Quote: %s
Incoming: %s/%d
Collector: %s
Refund wallet: %s
Sponsor: %s
Previous refund: %s
Responsibility: %s
ETH/USD: %s
USDC/USD: %s
Network budget in wei (L2, L1, operator): %s
USDC amounts in millionths. Round fees down.
%s: %s
Pending: %s
Already charged: %s
Network budget: %s
Cumulative payer cap including failed attempts: %s
Net refund: %s
Unused budget remains owed. No automatic second transfer.
Valid until (Unix): %d`, kind, chainassets.BaseSepoliaChainID, v.Contract, v.QuoteIdx, v.Incoming, v.LogIndex, v.Collector, v.Wallet, v.Sponsor, v.Outgoing, v.Responsibility, v.ETHUSD, v.USDCUSD, v.BudgetWei, amount, v.ExcessAtoms, v.PendingAtoms, v.ChargedAtoms, v.BudgetAtoms, v.TotalCapAtoms, v.NetAtoms, v.ValidUntil)
	}
	return fmt.Sprintf("DexWallet ETH %s refund v1\nNetwork: base-sepolia (%d)\nQuote: %s\nIncoming: %s/0\nCollector: %s\nRefund wallet: %s\nSponsor: %s\nPrevious refund: %s\nResponsibility: %s\nAll amounts in wei\n%s: %s\nPending: %s\nAlready charged: %s\nNetwork budget (L2, L1, operator): %s\nCumulative payer cap including failed attempts: %s\nNet refund: %s\nUnused budget remains owed. No automatic second transfer.\nValid until (Unix): %d", kind, chainassets.BaseSepoliaChainID, v.QuoteIdx, v.Incoming, v.Collector, v.Wallet, v.Sponsor, v.Outgoing, v.Responsibility, amount, v.ExcessAtoms, v.PendingAtoms, v.ChargedAtoms, v.BudgetWei, v.TotalCapAtoms, v.NetAtoms, v.ValidUntil)
}

func baseSurplusAmount(raw string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok || n.Sign() < 0 || n.BitLen() > 256 || n.String() != raw {
		return nil, chainsend.ErrConflict
	}
	return n, nil
}

// Keep the entire conversion exact until the final division into USDC atoms.
func baseFeeAtoms(asset string, wei *big.Int, ethUSD, usdcUSD string) (*big.Int, error) {
	if asset == chainassets.BaseSepoliaETH && ethUSD == "" && usdcUSD == "" {
		return wei, nil
	}
	eth, e1 := decimal.NewFromString(ethUSD)
	usdc, e2 := decimal.NewFromString(usdcUSD)
	if asset != baseusdc.AssetID || e1 != nil || e2 != nil || !eth.IsPositive() || !usdc.IsPositive() {
		return nil, chainsend.ErrConflict
	}
	atoms, _ := decimal.NewFromBigInt(wei, 6-18).Mul(eth).QuoRem(usdc, 0)
	return atoms.BigInt(), nil
}

// After an ordinary failure, charged includes the earlier approved costs.
// The next signature always covers the cumulative ceiling and a new net.
func (v *BaseSurplus) terms() error {
	pending, e := baseSurplusAmount(v.PendingAtoms)
	if e != nil {
		return e
	}
	prior, e := baseSurplusAmount(v.ChargedAtoms)
	if e != nil {
		return e
	}
	budget, e := baseSurplusAmount(v.BudgetWei)
	if e != nil || budget.Sign() == 0 || new(big.Int).Add(prior, pending).String() != v.ExcessAtoms || v.Wallet == v.Sponsor {
		return chainsend.ErrConflict
	}
	budget, e = baseFeeAtoms(v.Asset, budget, v.ETHUSD, v.USDCUSD)
	if e != nil {
		return e
	}
	v.BudgetAtoms = budget.String()
	switch v.Responsibility {
	case SurplusPayer:
		pending.Sub(pending, budget)
		prior.Add(prior, budget)
	case SurplusPlatform:
		if prior.Sign() != 0 {
			return chainsend.ErrConflict
		}
	default:
		return chainsend.ErrConflict
	}
	if pending.Sign() <= 0 {
		return apperror.New(apperror.InsufficientBalance, nil)
	}
	v.TotalCapAtoms, v.NetAtoms = prior.String(), pending.String()
	return nil
}

func reviewBaseSurplus(ctx context.Context, tx sqlx.Session, src surplusSource, hash, fault string) (string, string, error) {
	var r model.ChainBaseSurplusReturn
	e := tx.QueryRowCtx(ctx, &r, "SELECT * FROM chain_base_surplus_return WHERE event_id=? FOR UPDATE", src.Event)
	before := fmt.Sprintf("%s/%d excess %s %s atoms", src.Signature, src.Position, src.Excess, src.Asset)
	if src.ReturnKind != "" {
		before = fmt.Sprintf("%s/%d %s full %s %s atoms", src.Signature, src.Position, src.ReturnKind, src.Excess, src.Asset)
	}
	if e == nil && r.AssetId != src.Asset {
		return "", "", chainreceipt.ErrReceiveConflict
	}
	if hash == "" {
		if e == nil {
			if r.Responsibility == fault {
				return "", "", nil
			}
			return "", "", chainreceipt.ErrReceiveConflict
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return "", "", e
		}
		var internal bool
		if e = tx.QueryRowCtx(ctx, &internal, "SELECT EXISTS(SELECT 1 FROM chain_receive_address WHERE network=? AND owner=?)", src.Network, src.Wallet); e != nil {
			return "", "", e
		}
		if internal {
			return "", "", chainreceipt.ErrReceiveMismatch
		}
		_, e = tx.ExecCtx(ctx, "INSERT INTO chain_base_surplus_return(event_id,asset_id,responsibility,state,pending_atoms) VALUES(?,?,?,?,?)", src.Event, src.Asset, fault, SurplusReady, src.Excess)
		return before, fault, e
	}
	if e != nil {
		return "", "", e
	}
	var a model.ChainBaseSurplusAttempt
	e = tx.QueryRowCtx(ctx, &a, `SELECT a.* FROM chain_base_surplus_attempt a JOIN base_payout p ON p.id=a.payout_id
 WHERE a.event_id=? AND p.tx_hash=? AND p.state=? AND a.failure_json IS NOT NULL FOR UPDATE`, src.Event, hash, chainsend.BaseFailed)
	if e != nil {
		return "", "", e
	}
	if a.FeeBearer == fault {
		return "", "", nil
	}
	if r.State != SurplusFeeReview || r.PayoutId != a.PayoutId || !a.ActualWei.Valid || a.FeeBearer != "" || r.PendingAtoms != a.GrossAtoms || r.ChargedAtoms != a.PriorAtoms || (fault == SurplusPayer && r.Responsibility != SurplusPayer) {
		return "", "", chainreceipt.ErrReceiveConflict
	}
	pending, charged, e := baseSurplusBalance(src.Asset, a, fault, a.ActualWei.String, "0")
	if e != nil || pending == "0" {
		return "", "", chainreceipt.ErrReceiveMismatch
	}
	if _, e = tx.ExecCtx(ctx, "UPDATE chain_base_surplus_attempt SET fee_bearer=? WHERE id=?", fault, a.Id); e != nil {
		return "", "", e
	}
	_, e = tx.ExecCtx(ctx, "UPDATE chain_base_surplus_return SET state=?,pending_atoms=?,charged_atoms=? WHERE event_id=?", SurplusReady, pending, charged, src.Event)
	return before + " failed " + hash, fmt.Sprintf("%s fee %s total charged %s pending %s", fault, a.ActualWei.String, charged, pending), e
}

// The signed net cannot change once sent. Keep unused gas as a separate
// outstanding liability. Never resend a delivered principal.
func baseSurplusBalance(asset string, a model.ChainBaseSurplusAttempt, fault, fee, sent string) (string, string, error) {
	pending, e := baseSurplusAmount(a.GrossAtoms)
	if e != nil {
		return "", "", e
	}
	charged, e := baseSurplusAmount(a.PriorAtoms)
	if e != nil {
		return "", "", e
	}
	amount, e := baseSurplusAmount(sent)
	if e != nil {
		return "", "", e
	}
	actual, e := baseSurplusAmount(fee)
	if e != nil {
		return "", "", e
	}
	cap, e := baseSurplusAmount(a.BudgetWei)
	if e != nil {
		return "", "", e
	}
	pending.Sub(pending, amount)
	if fault == SurplusPayer {
		if actual.Cmp(cap) > 0 {
			actual = cap
		}
		actual, e = baseFeeAtoms(asset, actual, a.EthUsd, a.UsdcUsd)
		if e != nil {
			return "", "", e
		}
		pending.Sub(pending, actual)
		charged.Add(charged, actual)
	} else if fault != SurplusPlatform {
		return "", "", chainsend.ErrConflict
	}
	if pending.Sign() < 0 {
		return "", "", chainsend.ErrConflict
	}
	return pending.String(), charged.String(), nil
}

func (v *BaseSurplus) showConsent() error {
	if v.ValidUntil <= time.Now().Unix() || v.State != SurplusReady {
		v.ETHUSD, v.USDCUSD = "", ""
		v.QuoteIdx, v.Sponsor, v.BudgetWei, v.ValidUntil = "", "", "", 0
		return nil
	}
	v.State = SurplusAuthorized
	return v.terms()
}
