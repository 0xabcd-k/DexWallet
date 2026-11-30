// tron_withdrawal_nile reads the network cost of a single native Nile transfer.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func run() error {
	rpc := flag.String("rpc", "https://nile.trongrid.io", "Nile FullNode endpoint")
	sender := flag.String("sender", "", "platform test wallet (Base58Check)")
	recipient := flag.String("recipient", "", "receiving test wallet (Base58Check)")
	sun := flag.Int64("sun", 0, "fixed payout amount in sun")
	flag.Parse()
	service, err := chainassets.New(chainassets.Config{
		Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: *rpc}},
	}, nil)
	if err != nil {
		return err
	}
	defer service.Close()
	cost, err := service.NileTRXWithdrawalCost(context.Background(), *sender, *recipient, *sun)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(cost)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
