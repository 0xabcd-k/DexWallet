//go:build integration

package chainassets

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Compare the order's actual allowance at the block immediately before and
// after its historical deposit. These calls need no signing key or test funds.
func TestLiveBaseDepositAuthorizationUse(t *testing.T) {
	rpc := os.Getenv("DEXWALLET_TEST_BASE_AUTHORIZATION_RPC")
	if rpc == "" {
		t.Skip("explicit read-only Base Sepolia archive RPC required")
	}
	service, err := New(Config{Timeout: 15 * time.Second, Networks: []Endpoint{{Network: BaseSepolia, URL: rpc}}}, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	for _, fixture := range []string{"eth-self", "eth-beneficiary", "usdc-self", "usdc-beneficiary"} {
		t.Run(fixture, func(t *testing.T) {
			var f struct {
				Quote    DepositPreview
				Evidence struct {
					Block struct {
						Hash   common.Hash
						Number hexutil.Uint64
					}
				}
			}
			raw, err := os.ReadFile("../chainreceipt/testdata/base-" + fixture + "-deposit.json")
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			var inclusion struct {
				Hash, ParentHash common.Hash
				Number           hexutil.Uint64
			}
			if err = service.baseSepoliaRPC(ctx, "eth_getBlockByNumber", []any{f.Evidence.Block.Number.String(), false}, &inclusion); err != nil {
				t.Fatal(err)
			}
			if inclusion.Hash != f.Evidence.Block.Hash || inclusion.ParentHash == (common.Hash{}) || inclusion.Number != f.Evidence.Block.Number {
				t.Fatal("historical deposit block mismatch")
			}
			for _, tc := range []struct {
				block common.Hash
				used  bool
			}{{inclusion.ParentHash, false}, {inclusion.Hash, true}} {
				used, err := service.BaseAuthorizationUsed(ctx, f.Quote, tc.block.Hex())
				if err != nil || used != tc.used {
					t.Fatalf("block %s used=%t want=%t error=%v", tc.block, used, tc.used, err)
				}
			}
			t.Logf("height=%d unused=%s used=%s", inclusion.Number, inclusion.ParentHash, inclusion.Hash)
		})
	}
}
