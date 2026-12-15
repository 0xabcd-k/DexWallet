package baseusdc

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
)

// An independent transfer has its own EIP-3009 nonce. The last four bytes
// distinguish separate transfers against the same released quote.
const returnNonceTag = "DXR1"

func ReturnReference(nonce common.Hash) (order, quote string, ok bool) {
	if string(nonce[:4]) != returnNonceTag {
		return "", "", false
	}
	order = fmt.Sprintf("%017d", binary.BigEndian.Uint64(nonce[4:12]))
	if len(order) != 17 {
		return "", "", false
	}
	return order, hex.EncodeToString(nonce[12:28]), true
}

// ParseIndependentAuthorization accepts only a direct transferWithAuthorization
// with validAfter=0. Re-encoding checks the selector, padding and signature
// against the token domain. The original merchant permission uses a different
// method and cannot serve as evidence for a second payment.
func ParseIndependentAuthorization(tx *types.Transaction) (Authorization, bool) {
	var a Authorization
	if tx == nil || tx.To() == nil || *tx.To() != common.HexToAddress(SepoliaContract) || tx.Value().Sign() != 0 || len(tx.Data()) != 4+9*32 {
		return a, false
	}
	words := tx.Data()[4:]
	word := func(i int) []byte { return words[32*i : 32*(i+1)] }
	expiry := new(big.Int).SetBytes(word(4))
	a = Authorization{
		From: common.BytesToAddress(word(0)), To: common.BytesToAddress(word(1)),
		Amount: new(big.Int).SetBytes(word(2)), ValidBefore: expiry.Int64(), Nonce: common.BytesToHash(word(5)),
	}
	if !expiry.IsInt64() || a.ValidBefore <= 0 || a.Amount.Sign() <= 0 || a.To == (common.Address{}) {
		return Authorization{}, false
	}
	var signature [65]byte
	copy(signature[:32], word(7))
	copy(signature[32:64], word(8))
	signature[64] = word(6)[31]
	data, err := a.Data(hexutil.Encode(signature[:]))
	return a, err == nil && bytes.Equal(data, tx.Data())
}
