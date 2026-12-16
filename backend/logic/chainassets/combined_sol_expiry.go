package chainassets

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/url"

	"github.com/mr-tron/base58"
)

const (
	solExpiryPageBlocks = 12
	// The recent blockhash queue currently accepts ages 0 through 150. A
	// shorter quoted window is insufficient evidence, even if time has passed.
	minSolProcessingAge = 150
)

type SolExpiryScan struct {
	Signature, StartHash, CheckedHash         string
	StartSlot, StartHeight, LastValidHeight   int64
	CheckedSlot, CheckedHeight, InvalidAtSlot int64
}

func (p SolExpiryScan) Complete() bool {
	return p.CheckedHeight > p.LastValidHeight && p.InvalidAtSlot >= p.CheckedSlot
}

// Bind the absence scan to the original signed transfer before touching
// history. The blockhash is taken from the independently reconstructed message.
func (q DepositPreview) CombinedSolExpiryWire(userSignature, signature string) ([]byte, string, error) {
	if !merchantSolAsset(q.AssetID) || q.CombinedBalanceUSD == "" {
		return nil, "", errors.New("expected combined Solana merchant payment")
	}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		return nil, "", err
	}
	return payment.signedWire(q, userSignature, signature)
}

func (payment MerchantSolPayment) signedWire(q DepositPreview, userSignature, signature string) ([]byte, string, error) {
	msg, err := payment.Terms.Check(q, q.FeePayer, userSignature)
	if err != nil {
		return nil, "", err
	}
	key, err := depositKey(q.FeePayer, false)
	sig, sigErr := base58.Decode(signature)
	if err != nil || sigErr != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key[:], msg, sig) {
		return nil, "", errors.New("original Devnet sponsor signature required")
	}
	userSig, _ := base58.Decode(userSignature)
	wire := append([]byte{2}, sig...)
	wire = append(wire, userSig...)
	// Terms.Check reconstructed the entire supported legacy message. All three
	// layouts (SOL, SPL, SPL with ATA creation) have a one-byte account count.
	offset := 4 + 32*int(msg[3])
	return append(wire, msg...), base58.Encode(msg[offset : offset+32]), nil
}

type solExpiryBlock struct {
	Blockhash, PreviousBlockhash string
	ParentSlot, BlockHeight      int64
	Signatures                   []string
}

func solHistoryKey(s string, size int) bool {
	if len(s) < size || len(s) > 2*size {
		return false
	}
	b, err := base58.Decode(s)
	return err == nil && len(b) == size
}

func (p SolExpiryScan) Matches(signature, hash string, start, lastValid int64) bool {
	return p.Signature == signature && p.StartHash == hash && p.StartSlot == start && start > 0 &&
		p.StartHeight > 0 && p.LastValidHeight == lastValid && lastValid-p.StartHeight >= minSolProcessingAge &&
		p.CheckedSlot >= start && p.CheckedHeight >= p.StartHeight && p.CheckedSlot-start >= p.CheckedHeight-p.StartHeight &&
		p.CheckedHeight-1 <= lastValid && ((p.CheckedHeight <= lastValid && p.InvalidAtSlot == 0) || p.Complete()) && solHistoryKey(p.CheckedHash, 32) &&
		(p.CheckedHeight != p.StartHeight || (p.CheckedSlot == start && p.CheckedHash == hash))
}

// Scan one finalized, parent-linked page. The caller persists successful pages.
// A missing list, broken parent link, or a hit without a receipt keeps the order held.
func (s *Service) ScanCombinedSolExpiry(ctx context.Context, signature, hash string, start, lastValid int64, prior SolExpiryScan) (SolExpiryScan, error) {
	if start <= 0 || lastValid <= 0 || !solHistoryKey(signature, 64) || !solHistoryKey(hash, 32) {
		return prior, errors.New("invalid signed SOL expiry window")
	}
	var network Network
	for _, n := range s.networks {
		if n.ID == SolanaDevnet && n.Enabled {
			network = n
			break
		}
	}
	if network.ID != SolanaDevnet {
		return prior, errors.New("Devnet history endpoint required")
	}
	endpoint := s.endpoints[network.ID]
	if err := s.checkNetwork(ctx, network, endpoint); err != nil {
		return prior, err
	}
	rpcURL, err := url.Parse(endpoint.URL)
	if err != nil {
		return prior, err
	}
	block := func(slot int64) (solExpiryBlock, error) {
		var b solExpiryBlock
		if rpcURL.Hostname() == "api.devnet.solana.com" {
			if err := s.publicSolHistory.Wait(ctx); err != nil {
				return b, err
			}
		}
		err := s.rpc(ctx, network, endpoint, "getBlock", []any{slot, map[string]any{"commitment": "finalized", "transactionDetails": "signatures", "maxSupportedTransactionVersion": 0, "rewards": false}}, &b)
		if err != nil {
			return b, fmt.Errorf("read finalized Devnet slot %d: %w", slot, err)
		}
		if !solHistoryKey(b.Blockhash, 32) || !solHistoryKey(b.PreviousBlockhash, 32) || b.PreviousBlockhash == b.Blockhash || b.ParentSlot <= 0 || b.ParentSlot >= slot || b.BlockHeight <= 0 || b.Signatures == nil {
			return b, fmt.Errorf("incomplete finalized Devnet block at slot %d", slot)
		}
		for _, id := range b.Signatures {
			if !solHistoryKey(id, 64) {
				return b, fmt.Errorf("invalid signature list at slot %d", slot)
			}
			if id == signature {
				return b, fmt.Errorf("original signature found in finalized slot %d; recover its receipt", slot)
			}
		}
		return b, nil
	}

	p := prior
	if p == (SolExpiryScan{}) {
		var height int64
		if err := s.rpc(ctx, network, endpoint, "getBlockHeight", []any{map[string]string{"commitment": "finalized"}}, &height); err != nil {
			return prior, err
		}
		if height <= lastValid {
			return prior, errors.New("finalized height has not passed the original execution window")
		}
		b, err := block(start)
		if err != nil {
			return prior, err
		}
		if b.Blockhash != hash {
			return prior, errors.New("finalized start slot does not match signed blockhash")
		}
		p = SolExpiryScan{Signature: signature, StartHash: hash, StartSlot: start, StartHeight: b.BlockHeight, LastValidHeight: lastValid, CheckedSlot: start, CheckedHeight: b.BlockHeight, CheckedHash: hash}
	}
	if !p.Matches(signature, hash, start, lastValid) {
		return prior, errors.New("expiry checkpoint or execution window differs from original")
	}
	if p.Complete() {
		return p, nil
	}
	count := min(int64(solExpiryPageBlocks), lastValid-p.CheckedHeight+1)
	var slots []int64
	if err := s.rpc(ctx, network, endpoint, "getBlocksWithLimit", []any{p.CheckedSlot + 1, count, map[string]string{"commitment": "finalized"}}, &slots); err != nil {
		return prior, err
	}
	if int64(len(slots)) != count {
		return prior, fmt.Errorf("incomplete finalized page after slot %d: received %d of %d blocks", p.CheckedSlot, len(slots), count)
	}
	for _, slot := range slots {
		b, err := block(slot)
		if err != nil {
			return prior, err
		}
		if slot <= p.CheckedSlot || b.ParentSlot != p.CheckedSlot || b.PreviousBlockhash != p.CheckedHash || b.BlockHeight != p.CheckedHeight+1 {
			return prior, fmt.Errorf("gap or fork between finalized slots %d and %d", p.CheckedSlot, slot)
		}
		p.CheckedSlot, p.CheckedHeight, p.CheckedHash = slot, b.BlockHeight, b.Blockhash
	}
	if p.CheckedHeight > lastValid {
		var valid struct {
			Context struct{ Slot int64 }
			Value   *bool
		}
		if err := s.rpc(ctx, network, endpoint, "isBlockhashValid", []any{hash, map[string]any{"commitment": "finalized", "minContextSlot": p.CheckedSlot}}, &valid); err != nil {
			return prior, err
		}
		if valid.Value == nil || *valid.Value || valid.Context.Slot < p.CheckedSlot {
			return prior, errors.New("finalized node has not confirmed expiration of the signed blockhash")
		}
		p.InvalidAtSlot = valid.Context.Slot
	}
	return p, nil
}
