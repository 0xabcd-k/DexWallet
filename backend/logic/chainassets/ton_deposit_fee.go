package chainassets

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

const (
	tonDepositAsset          = TONTestnetNative
	tonTestnetGlobalID       = -3
	TONDepositAttachmentNano = 3_000_000 // Fixed advance on legacy orders and upper bound for quote simulations.
	tonRelayValidity         = 5 * time.Minute
	maxTONFeeSimulations     = 3
)

// PlatformWallet is both the dispatcher and the final recipient of the native payment.
type TONDepositFeeConfig struct{ PlatformWallet, TonAPIURL string }
type tonDepositRoute struct {
	platform string
	emulator Endpoint
}

func newTONDepositRoute(c TONDepositFeeConfig, n Network) (*tonDepositRoute, error) {
	platform, err := normalizeAddress(n, c.PlatformWallet)
	if err != nil || !strings.HasPrefix(platform, "0:") || platform == "0:"+strings.Repeat("0", 64) {
		return nil, fmt.Errorf("invalid TON deposit platform wallet")
	}
	endpoint := Endpoint{Network: TONTestnet, URL: c.TonAPIURL}
	if err := (Config{Networks: []Endpoint{endpoint}}).Check(); err != nil {
		return nil, fmt.Errorf("TON deposit emulation endpoint: %w", err)
	}
	return &tonDepositRoute{platform, endpoint}, nil
}

func (s *Service) previewTONDeposit(ctx context.Context, user int64, assetID string, amount depositAmount, walletAddress string, now func() time.Time) (DepositPreview, error) {
	return s.previewTONDepositWithChange(ctx, user, assetID, amount, walletAddress, now, nil)
}

func (s *Service) previewTONDepositWithChange(ctx context.Context, user int64, assetID string, amount depositAmount, walletAddress string, now func() time.Time, change *tonMerchantChange) (DepositPreview, error) {
	var empty DepositPreview
	route := s.quotes.ton[assetID]
	if route == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("TON wallet fee preview disabled"))
	}
	entry := s.quotes.assets[assetID]
	n := entry.network
	wallet, err := normalizeAddress(n, walletAddress)
	if err != nil || !strings.HasPrefix(wallet, "0:") || wallet == route.platform || wallet == "0:"+strings.Repeat("0", 64) {
		return empty, badTarget("invalid TON deposit source")
	}
	start := now()
	prices, err := s.depositPrices(ctx, assetID, start)
	if err != nil {
		return empty, err
	}
	estimate := func(cost, paid decimal.Decimal) (DepositPreview, error) {
		if gap := amount.tonGap; gap != nil {
			// The principal is already denominated in the original asset. Never
			// round-trip it through USD or deduct network cost from this amount.
			return gap.preview(assetID, entry.asset.Decimals, cost, paid, start, prices)
		}
		return s.depositQuote(assetID, amount, cost, paid, start, prices)
	}
	q, err := estimate(decimal.Zero, decimal.Zero)
	if err != nil {
		return empty, err
	}
	if s.limiter == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("chain query limiter not configured"))
	}
	if err = s.limiter.Allow(ctx, user); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	at, err := s.tonDepositHead(ctx, n, route.emulator, now)
	if err != nil {
		return empty, err
	}
	source, err := s.tonDepositWallet(ctx, n, route.emulator, wallet)
	if err != nil {
		return empty, err
	}
	platform, err := s.tonDepositWallet(ctx, n, route.emulator, route.platform)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("TON deposit platform wallet: %w", err))
	}
	var token *tonDepositJetton
	balance := source.balance
	var jettonFundingNano int64
	if assetID != tonDepositAsset {
		token, err = s.tonDepositJetton(ctx, n, route.emulator, source.addr, platform.addr)
		if err != nil {
			return empty, err
		}
		balance = token.balance
		jettonFundingNano = tonJettonActionNano
	}
	sponsored := s.quotes.tonExecution[assetID] || amount.merchantOrder != ""
	var rent tonDepositRent
	attempts := maxTONFeeSimulations
	if sponsored {
		rent, err = s.tonStorageAllowance(ctx, n, route.emulator, source, at, token)
		if err != nil {
			return empty, apperror.New(apperror.ServiceUnavailable, err)
		}
		attempts++ // Verify the resized relay as well as the final payment quantity.
	}
	advance := uint32(TONDepositAttachmentNano)
	deadline := uint32(at.Add(tonRelayValidity).Unix())
	nativeBody := cell.BeginCell().EndCell()
	if gap := amount.tonGap; gap != nil {
		deadline = uint32(min(int64(deadline), gap.expires))
		nativeBody, err = gap.body()
		if err != nil {
			return empty, err
		}
	}
	if amount.merchantOrder != "" {
		nativeBody, err = tonMerchantComment(amount.merchantOrder)
		if err != nil {
			return empty, err
		}
	}
	for attempt := 0; attempt < attempts; attempt++ {
		pay, _ := decimal.NewFromString(q.PayQuantity)
		if attempt == 0 && amount.merchantOrder != "" && token == nil {
			// A tiny principal alone can exhaust the recipient W5's gas. Size
			// only the first probe from the relay advance. The final trace must
			// still match the exact principal plus the computed fee budget.
			probe := decimal.Min(balance, decimal.New(int64(advance), -9))
			pay = decimal.Max(pay, probe)
		}
		if balance.LessThan(pay) {
			// A Jetton wallet may pay part of its gas separately. Its final
			// token amount can fit even when the initial zero-fee probe cannot.
			if attempt != 0 || amount.beneficiary == nil || token == nil || !balance.IsPositive() {
				return empty, apperror.New(apperror.InsufficientBalance, nil)
			}
			pay = balance
		}
		message, err := buildScopedTONRelay(source, platform, token, pay.Shift(int32(entry.asset.Decimals)).BigInt(), deadline, advance, nativeBody, make([]byte, 64), make([]byte, 64), amount.tonGap)
		if err != nil {
			return empty, err
		}
		trace, err := s.emulateTONDeposit(ctx, n, route.emulator, message)
		if err != nil {
			return empty, apperror.New(apperror.ServiceUnavailable, err)
		}
		budget, err := trace.budget(message, source, platform, token, pay, at, true)
		if err != nil && !(sponsored && err == errTONW5Advance) {
			return empty, apperror.New(apperror.ServiceUnavailable, err)
		}
		nextAdvance := advance
		if sponsored {
			// Only W5 rent belongs in the advance. The token wallet's rent is
			// already included in the separate network budget.
			nano := budget.execution.Add(rent.w5).Shift(9)
			if !nano.IsInteger() || !nano.IsPositive() || nano.GreaterThan(decimal.NewFromInt(TONDepositAttachmentNano)) {
				return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("TON W5 funding exceeds the relay advance limit"))
			}
			nextAdvance = uint32(nano.IntPart())
		}
		billable := budget.network.Sub(budget.platformStorage)
		estimated := billable.Add(rent.total)
		next, err := estimate(estimated, budget.senderPaid)
		if err != nil {
			return empty, err
		}
		if next.PayQuantity == pay.String() && nextAdvance == advance {
			attached := decimal.New(int64(advance)+jettonFundingNano, -9)
			if platform.balance.LessThan(attached.Add(budget.dispatch)) {
				return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("platform TON balance cannot cover dispatch and relay attachment"))
			}
			if change != nil {
				if token == nil {
					*change, err = s.estimateTONMerchantChange(ctx, n, route.emulator, platform, source, estimated, at, rent.w5)
				} else {
					principal, _ := merchantCoinAmounts(decimal.RequireFromString(next.TargetUSD), decimal.Zero, prices.pay, tonJettonDecimals)
					query := binary.BigEndian.Uint64(message.external.Hash()[:8])
					*change, err = s.estimateTONMerchantJettonChange(ctx, n, route.emulator, platform, source, token, pay.Sub(principal), query, at)
				}
				if err != nil {
					return empty, apperror.New(apperror.ServiceUnavailable, err)
				}
			}
			next.ExpiresAt = min(next.ExpiresAt, at.Add(depositPreviewTTL).UnixMilli())
			if now().UnixMilli() >= next.ExpiresAt {
				return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("TON estimate expired"))
			}
			// Only the order's network budget sets the indicative USD ceiling.
			// Showing the ceiling does not reserve dollars or authorize a transfer.
			if sponsored {
				next.TONFailureFeeCapUSD = estimated.Mul(prices.native).Truncate(2).StringFixed(2)
				next.TON = &TONDepositTerms{SeparatePlatformStorage: true, SimulatedGas: billable.String(), UserKey: hex.EncodeToString(source.key), PlatformKey: hex.EncodeToString(platform.key), UserSeqno: uint32(source.seqno), PlatformSeqno: uint32(platform.seqno), ValidUntil: deadline, AuthorizationHash: hex.EncodeToString(message.userPayload.Hash())}
				if token != nil {
					next.TON.SenderPaidGas = budget.senderPaid.String()
					next.TON.JettonWalletCode = hex.EncodeToString(token.code.ToBOC())
				}
			}
			next.FeeFundingPending = true
			next.Recipient, next.FeePayer = route.platform, route.platform
			next.WalletAddress = walletAddress
			next.EmulatedMessageHash = hex.EncodeToString(message.external.Hash())
			next.RelayAttached, next.RelaySurplus = attached.String(), decimal.New(int64(advance), -9).Sub(budget.execution).String()
			if token != nil {
				next.EstimatedSenderPaidGas = budget.senderPaid.String()
				next.JettonExcess = budget.excess.String()
				next.AccountFunding = budget.reserve.String()
				next.AccountFundingUSD = budget.reserve.Mul(prices.native).String()
			}
			return next, nil
		}
		q, advance = next, nextAdvance
	}
	return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("TON fee changed during deposit estimate"))
}

func (s *Service) tonDepositHead(ctx context.Context, n Network, endpoint Endpoint, now func() time.Time) (time.Time, error) {
	var head struct {
		GlobalID  int   `json:"global_id"`
		Workchain *int  `json:"workchain_id"`
		Time      int64 `json:"gen_utime"`
		Seqno     int64
	}
	if err := s.request(ctx, n, endpoint, "/v2/blockchain/masterchain-head", nil, nil, &head); err != nil {
		return time.Time{}, apperror.New(apperror.ServiceUnavailable, err)
	}
	at := time.Unix(head.Time, 0)
	age := now().Sub(at)
	if head.GlobalID != tonTestnetGlobalID || head.Workchain == nil || *head.Workchain != -1 || head.Seqno <= 0 || age < 0 || age >= depositPreviewTTL {
		return time.Time{}, apperror.New(apperror.ServiceUnavailable, invalid("incorrect or stale TON testnet head"))
	}
	return at, nil
}
