package baseusdc

import (
	"encoding/binary"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestIndependentWalletAuthorization(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	contract := common.HexToAddress(SepoliaContract)
	a := Authorization{From: crypto.PubkeyToAddress(key.PublicKey), To: common.HexToAddress("0x1234"), Amount: big.NewInt(10000), ValidBefore: 2000000000}
	copy(a.Nonce[:4], "DXR1")
	binary.BigEndian.PutUint64(a.Nonce[4:12], 4677764173951804)
	const quote = "25547d5dc57fbc0d30fb3b0a7dce0e2a"
	copy(a.Nonce[12:28], hexutil.MustDecode("0x"+quote))
	a.Nonce[31] = 1
	order, id, ok := ReturnReference(a.Nonce)
	if !ok || order != "04677764173951804" || id != quote {
		t.Fatal("lost order identity", order, id)
	}
	invalid := a.Nonce
	binary.BigEndian.PutUint64(invalid[4:12], 100000000000000000)
	if _, q, ok := ReturnReference(invalid); ok || q != "" {
		t.Fatal("oversized order accepted")
	}
	original, err := OrderNonce(quote, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok = ReturnReference(original); ok {
		t.Fatal("mistook original payment for a separate receipt")
	}

	sign := func(grant Authorization) []byte {
		sig, e := crypto.Sign(grant.Digest().Bytes(), key)
		if e != nil {
			t.Fatal(e)
		}
		sig[64] += 27
		data, e := grant.Data(hexutil.Encode(sig))
		if e != nil {
			t.Fatal(e)
		}
		return data
	}
	transfer := sign(a)
	parse := func(data []byte) (Authorization, bool) {
		return ParseIndependentAuthorization(types.NewTx(&types.DynamicFeeTx{To: &contract, Data: data}))
	}
	got, ok := parse(transfer)
	if !ok || got.Nonce != a.Nonce || got.Amount.Cmp(a.Amount) != 0 || got.To != a.To || got.From != a.From || got.ValidBefore != a.ValidBefore {
		t.Fatal("valid separate transfer rejected")
	}
	for _, offset := range []int{0, 4, 4 + 2*32 + 31, 4 + 3*32 + 31, 4 + 5*32 + 31, 4 + 7*32} {
		changed := append([]byte(nil), transfer...)
		changed[offset] ^= 1
		if _, ok := parse(changed); ok {
			t.Fatal("accepted tampered authorization", offset)
		}
	}
	a.Receive = true
	if _, ok := parse(sign(a)); ok {
		t.Fatal("accepted original merchant method")
	}
}
