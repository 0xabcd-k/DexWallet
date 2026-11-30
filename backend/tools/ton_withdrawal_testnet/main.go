package main

import (
	"fmt"
	"os"

	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func main() {
	if err := withdrawalprobe.Run(chainassets.TONTestnetNative); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
