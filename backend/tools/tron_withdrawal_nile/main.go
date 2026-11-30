// tron_withdrawal_nile estimates a native or project USDT transfer, or executes an existing test withdrawal.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "order" {
		os.Args = append(os.Args[:1], os.Args[2:]...)
		return withdrawalprobe.Run(chainassets.TRONNileTRX)
	}
	usdt := len(os.Args) > 1 && os.Args[1] == "usdt"
	args := os.Args[1:]
	flags := flag.NewFlagSet("tron_withdrawal_nile", flag.ExitOnError)
	var atoms string
	var feeLimit, sun int64
	var contract string
	if usdt {
		args = args[1:]
		contract = chainassets.NileDepositUSDTContract
		flags.StringVar(&atoms, "atoms", "", "project Nile USDT amount in six-decimal base units")
		flags.Int64Var(&feeLimit, "fee-limit-sun", 0, "Energy fee limit for the simulated transfer, in sun")
	} else {
		flags.Int64Var(&sun, "sun", 0, "fixed native payout amount in sun")
	}
	rpc := flags.String("rpc", "https://nile.trongrid.io", "Nile FullNode endpoint")
	sender := flags.String("sender", "", "platform test wallet (Base58Check)")
	recipient := flags.String("recipient", "", "receiving test wallet (Base58Check)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	service, err := chainassets.New(chainassets.Config{
		Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: *rpc, TestUSDTContract: contract}},
	}, nil)
	if err != nil {
		return err
	}
	defer service.Close()
	if usdt {
		cost, err := service.NileUSDTWithdrawalCost(context.Background(), *sender, *recipient, atoms, feeLimit)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(cost)
	}
	cost, err := service.NileTRXWithdrawalCost(context.Background(), *sender, *recipient, sun)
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
