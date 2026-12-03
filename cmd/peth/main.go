// Package main is the entry point for the peth CLI.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/charkala/peth/internal/chain"
	"github.com/charkala/peth/internal/client"
	"github.com/charkala/peth/internal/dapp"
	"github.com/charkala/peth/internal/event"
	"github.com/charkala/peth/internal/lifecycle"
	"github.com/charkala/peth/internal/script"
	"github.com/charkala/peth/internal/tx"
	"github.com/charkala/peth/internal/update"
	"github.com/charkala/peth/internal/wallet"
)

// version is set at build time via -ldflags.
var version = "dev"

// appConfig holds injectable dependencies for testing.
type appConfig struct {
	walletDir        string
	customChainsPath string
	activeChainPath  string
	devchainPath     string          // JSON state of the running devchain
	extensionDir     string          // unpacked browser extension written by 'peth start'
	browser          client.Pinchtab // nil: connect to Pinchtab from flags and env
}

// defaultConfig returns the default appConfig using the user's home directory.
func defaultConfig() (appConfig, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return appConfig{}, fmt.Errorf("cannot determine home directory: %w", err)
	}
	return appConfig{
		walletDir:        filepath.Join(home, ".peth", "wallets"),
		customChainsPath: filepath.Join(home, ".peth", "chains.json"),
		activeChainPath:  filepath.Join(home, ".peth", "active-chain"),
		devchainPath:     filepath.Join(home, ".peth", "devchain.json"),
		extensionDir:     filepath.Join(home, ".peth", "extension"),
	}, nil
}

func main() {
	cfg, err := defaultConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if err := run(os.Args[1:], os.Stdout, os.Stderr, execPassthrough, cfg); err != nil {
		if exitErr, ok := err.(*exitError); ok {
			os.Exit(exitErr.code)
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer, passthrough passthroughFunc, cfg appConfig) error {
	fs := flag.NewFlagSet("peth", flag.ContinueOnError)
	fs.SetOutput(stderr)

	host := fs.String("host", "localhost", "Pinchtab host")
	port := fs.Int("port", 9867, "Pinchtab port")
	token := fs.String("token", "", "Pinchtab auth token")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUsage(stdout)
			return nil
		}
		return err
	}

	remaining := fs.Args()

	if len(remaining) == 0 {
		printUsage(stdout)
		return nil
	}

	cmd := remaining[0]
	cmdArgs := remaining[1:]

	// Explicit connection flags reach passthrough commands through the
	// environment variables the pinchtab CLI reads.
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "host", "port":
			os.Setenv("PINCHTAB_URL", fmt.Sprintf("http://%s:%d", *host, *port))
		case "token":
			os.Setenv("PINCHTAB_TOKEN", *token)
		}
	})

	// Lazy builders for shared dependencies.
	makeClient := func() client.Pinchtab {
		if cfg.browser != nil {
			return cfg.browser
		}
		return client.FromEnv(fmt.Sprintf("http://%s:%d", *host, *port), *token)
	}

	makeKeystore := func() (*wallet.Keystore, error) {
		return wallet.NewKeystore(cfg.walletDir)
	}

	makeRegistry := func() *chain.Registry {
		reg := chain.NewRegistry()
		_ = reg.LoadCustom(cfg.customChainsPath)
		return reg
	}

	// syncBrowser shows the active wallet and chain to the page. Without an
	// active wallet there is nothing to show.
	syncBrowser := func() error {
		st, err := browserState(cfg, makeRegistry())
		if err != nil {
			return nil
		}
		return dapp.SetState(makeClient(), st)
	}

	// Anything peth doesn't implement goes to pinchtab, so new pinchtab
	// commands work without a peth release.
	if !isPethCommand(cmd) {
		if cmd == "ss" { // removed in pinchtab v0.15
			cmd = "screenshot"
		}
		if err := passthrough(cmd, cmdArgs); err != nil {
			return err
		}
		// The extension keeps the state across page loads, but a fresh
		// browser has none until peth pushes it.
		if cmd == "nav" {
			if err := syncBrowser(); err != nil {
				fmt.Fprintf(stderr, "peth: wallet not exposed to the page: %v\n", err)
			}
		}
		return nil
	}

	switch cmd {
	case "version":
		fmt.Fprintf(stdout, "peth version %s\n", version)
		return nil

	case "help", "--help":
		printUsage(stdout)
		return nil

	// --- Wallet commands ---
	case "wallet":
		return runWallet(cmdArgs, stdout, makeKeystore)

	// --- Chain commands ---
	case "chain":
		return runChain(cmdArgs, stdout, makeRegistry, cfg.customChainsPath, cfg.activeChainPath, func() { _ = syncBrowser() })

	// --- Transaction commands ---
	case "tx":
		return runTx(cmdArgs, stdout, makeKeystore, makeRegistry, cfg.activeChainPath)

	// --- Token commands ---
	case "token":
		return runToken(cmdArgs, stdout, makeKeystore, makeRegistry, cfg.activeChainPath)

	// --- Assert commands ---
	case "assert":
		return runAssert(cmdArgs, stdout, makeRegistry, cfg.activeChainPath)

	// --- dApp commands ---
	case "dapp":
		return runDapp(cmdArgs, stdout, makeClient(), func() (dapp.State, error) { return browserState(cfg, makeRegistry()) }, func(b client.Pinchtab) (*dapp.Approver, error) {
			return newApprover(b, makeKeystore, makeRegistry(), cfg.activeChainPath)
		})

	// --- Script runner ---
	case "run":
		return runScript(cmdArgs, stdout, makeClient, makeKeystore, makeRegistry)

	// --- Event listener ---
	case "wait":
		return runWait(cmdArgs, stdout, makeRegistry, cfg.activeChainPath)

	// --- Devchain ---
	case "devchain":
		return runDevchain(cmdArgs, stdout, makeRegistry, cfg)

	// --- Lifecycle ---
	case "start":
		return runStart(cmdArgs, stdout, cfg.extensionDir)

	case "stop":
		return runStop()

	case "update":
		return runUpdate(stdout)

	default:
		return fmt.Errorf("unknown command: %s", cmd)
	}
}

// --- Wallet subcommands ---

func runWallet(args []string, stdout io.Writer, makeKeystore func() (*wallet.Keystore, error)) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: peth wallet <create|import|list|use> [args...]")
	}

	ks, err := makeKeystore()
	if err != nil {
		return err
	}

	switch args[0] {
	case "create":
		if len(args) < 2 {
			return fmt.Errorf("usage: peth wallet create <name>")
		}
		key, err := ks.Create(args[1])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Created wallet %q: %s\n", key.Name, key.Address)
		return nil

	case "import":
		if len(args) < 3 {
			return fmt.Errorf("usage: peth wallet import <name> <key|mnemonic>")
		}
		input := strings.Join(args[2:], " ")
		key, err := ks.Import(args[1], input)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Imported wallet %q: %s\n", key.Name, key.Address)
		return nil

	case "list":
		keys, err := ks.List()
		if err != nil {
			return err
		}
		active, _ := ks.ActiveName()
		if len(keys) == 0 {
			fmt.Fprintln(stdout, "No wallets found.")
			return nil
		}
		for _, k := range keys {
			marker := "  "
			if active == k.Name {
				marker = "* "
			}
			fmt.Fprintf(stdout, "%s%s  %s\n", marker, k.Name, k.Address)
		}
		return nil

	case "use":
		if len(args) < 2 {
			return fmt.Errorf("usage: peth wallet use <name>")
		}
		if err := ks.Use(args[1]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Active wallet set to %q\n", args[1])
		return nil

	case "sign":
		return runWalletSign(args[1:], stdout, makeKeystore)

	default:
		return fmt.Errorf("unknown wallet command: %s", args[0])
	}
}

// --- Chain subcommands ---

// activeChain reads the persisted active chain name, defaulting to "ethereum".
func activeChain(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "ethereum"
	}
	name := strings.TrimSpace(string(data))
	if name == "" {
		return "ethereum"
	}
	return name
}

// writeActiveChain makes c the default chain for later commands.
func writeActiveChain(path string, c *chain.Chain) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("persist active chain: %w", err)
	}
	if err := os.WriteFile(path, []byte(c.Name), 0600); err != nil {
		return fmt.Errorf("persist active chain: %w", err)
	}
	return nil
}

// runChain handles chain commands. onSwitch runs after the active chain changes.
func runChain(args []string, stdout io.Writer, makeRegistry func() *chain.Registry, customChainsPath string, activeChainPath string, onSwitch func()) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: peth chain <list|switch|add> [args...]")
	}

	reg := makeRegistry()

	switch args[0] {
	case "list":
		chains := reg.List()
		for _, c := range chains {
			testnet := ""
			if c.Testnet {
				testnet = " (testnet)"
			}
			fmt.Fprintf(stdout, "%-20s  ID: %-8d %s%s\n", c.Name, c.ID, c.NativeCurrency.Symbol, testnet)
		}
		return nil

	case "switch":
		if len(args) < 2 {
			return fmt.Errorf("usage: peth chain switch <name|id>")
		}
		c, err := reg.Get(args[1])
		if err != nil {
			return err
		}
		if err := writeActiveChain(activeChainPath, c); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Switched to %s (chain ID: %d)\n", c.Name, c.ID)
		if onSwitch != nil {
			onSwitch() // best effort: tell an open dApp about the new chain
		}
		return nil

	case "add":
		addFs := flag.NewFlagSet("chain add", flag.ContinueOnError)
		name := addFs.String("name", "", "Chain name")
		rpc := addFs.String("rpc", "", "RPC URL")
		chainID := addFs.Uint64("chain-id", 0, "Chain ID")
		symbol := addFs.String("symbol", "ETH", "Native currency symbol")
		if _, err := parseFlags(addFs, args[1:]); err != nil {
			return err
		}
		if *name == "" || *rpc == "" || *chainID == 0 {
			return fmt.Errorf("usage: peth chain add --name <name> --rpc <url> --chain-id <id>")
		}
		c, err := reg.AddCustom(chain.CustomChainOpts{
			Name:                 *name,
			RPCURL:               *rpc,
			ChainID:              *chainID,
			NativeCurrencySymbol: *symbol,
		})
		if err != nil {
			return err
		}
		if err := reg.SaveCustom(customChainsPath); err != nil {
			return fmt.Errorf("save custom chains: %w", err)
		}
		fmt.Fprintf(stdout, "Added chain %q (ID: %d, RPC: %s)\n", c.Name, c.ID, *rpc)
		return nil

	default:
		return fmt.Errorf("unknown chain command: %s", args[0])
	}
}

// --- Transaction subcommands ---

func runTx(args []string, stdout io.Writer, makeKeystore func() (*wallet.Keystore, error), makeRegistry func() *chain.Registry, activeChainPath string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: peth tx <send> [flags]")
	}

	switch args[0] {
	case "send":
		sendFs := flag.NewFlagSet("tx send", flag.ContinueOnError)
		to := sendFs.String("to", "", "Recipient address")
		value := sendFs.String("value", "0", "Value in ETH")
		chainName := sendFs.String("chain", activeChain(activeChainPath), "Chain name or ID")
		gasStrategy := sendFs.String("gas-strategy", "normal", "Gas strategy: fast|normal|slow")
		dryRun := sendFs.Bool("dry-run", false, "Simulate without sending")
		if _, err := parseFlags(sendFs, args[1:]); err != nil {
			return err
		}
		if *to == "" {
			return fmt.Errorf("usage: peth tx send --to <address> [--value <amount>] [--chain <name>]")
		}
		if err := tx.ValidateAddress(*to); err != nil {
			return err
		}

		ks, err := makeKeystore()
		if err != nil {
			return err
		}
		activeKey, err := ks.Active()
		if err != nil {
			return err
		}

		reg := makeRegistry()
		c, err := reg.Get(*chainName)
		if err != nil {
			return err
		}
		if len(c.RPCURLs) == 0 {
			return fmt.Errorf("no RPC URL configured for chain %s", c.Name)
		}
		rpcURL := c.RPCURLs[0]

		builder := tx.NewBuilder().
			From(activeKey.Address).
			To(*to).
			Value(*value).
			ChainID(c.ID)

		transaction, err := builder.Build()
		if err != nil {
			return err
		}

		if *dryRun {
			sim := tx.NewRPCSimulator()
			result, err := sim.Simulate(rpcURL, transaction)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Simulation: success=%v, gas=%d\n", result.Success, result.GasUsed)
			if result.RevertReason != "" {
				fmt.Fprintf(stdout, "Revert: %s\n", result.RevertReason)
			}
			return nil
		}

		result, err := tx.SendTx(rpcURL, activeKey.PrivateKey, transaction, tx.GasStrategy(*gasStrategy))
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Transaction sent: %s\n", result.Hash)
		return nil

	default:
		return fmt.Errorf("unknown tx command: %s", args[0])
	}
}

// --- Token subcommands ---

func runToken(args []string, stdout io.Writer, makeKeystore func() (*wallet.Keystore, error), makeRegistry func() *chain.Registry, activeChainPath string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: peth token <approve> [flags]")
	}

	switch args[0] {
	case "approve":
		approveFs := flag.NewFlagSet("token approve", flag.ContinueOnError)
		tokenAddr := approveFs.String("token", "", "Token contract address")
		spender := approveFs.String("spender", "", "Spender address")
		amount := approveFs.String("amount", "", "Amount to approve")
		chainName := approveFs.String("chain", activeChain(activeChainPath), "Chain name or ID")
		gasStrategy := approveFs.String("gas-strategy", "normal", "Gas strategy: fast|normal|slow")
		if _, err := parseFlags(approveFs, args[1:]); err != nil {
			return err
		}
		if *tokenAddr == "" || *spender == "" || *amount == "" {
			return fmt.Errorf("usage: peth token approve --token <addr> --spender <addr> --amount <n>")
		}

		ks, err := makeKeystore()
		if err != nil {
			return err
		}
		activeKey, err := ks.Active()
		if err != nil {
			return err
		}

		reg := makeRegistry()
		c, err := reg.Get(*chainName)
		if err != nil {
			return err
		}
		if len(c.RPCURLs) == 0 {
			return fmt.Errorf("no RPC URL configured for chain %s", c.Name)
		}

		erc20 := tx.NewERC20(*tokenAddr, c.ID)
		data, err := erc20.ApproveData(*spender, *amount)
		if err != nil {
			return err
		}

		transaction, err := tx.NewBuilder().
			From(activeKey.Address).
			To(*tokenAddr).
			Data(data).
			ChainID(c.ID).
			Build()
		if err != nil {
			return err
		}

		result, err := tx.SendTx(c.RPCURLs[0], activeKey.PrivateKey, transaction, tx.GasStrategy(*gasStrategy))
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Approval tx sent: %s\n", result.Hash)
		return nil

	default:
		return fmt.Errorf("unknown token command: %s", args[0])
	}
}

// --- Assert subcommands ---

func runAssert(args []string, stdout io.Writer, makeRegistry func() *chain.Registry, activeChainPath string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: peth assert <balance|tx|chain> [flags]")
	}

	reg := makeRegistry()

	switch args[0] {
	case "balance":
		assertFs := flag.NewFlagSet("assert balance", flag.ContinueOnError)
		gte := assertFs.String("gte", "", "Minimum balance in ETH")
		chainName := assertFs.String("chain", activeChain(activeChainPath), "Chain name or ID")
		pos, err := parseFlags(assertFs, args[1:])
		if err != nil {
			return err
		}
		addr := firstArg(pos)
		if addr == "" || *gte == "" {
			return fmt.Errorf("usage: peth assert balance <address> --gte <amount>")
		}
		c, err := reg.Get(*chainName)
		if err != nil {
			return err
		}
		if len(c.RPCURLs) == 0 {
			return fmt.Errorf("no RPC URL for chain %s", c.Name)
		}
		result, err := tx.AssertBalance(c.RPCURLs[0], addr, "gte", *gte)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s\n", result.Message)
		if !result.Passed {
			return fmt.Errorf("assertion failed")
		}
		return nil

	case "tx":
		assertFs := flag.NewFlagSet("assert tx", flag.ContinueOnError)
		status := assertFs.String("status", "success", "Expected status")
		chainName := assertFs.String("chain", activeChain(activeChainPath), "Chain name or ID")
		pos, err := parseFlags(assertFs, args[1:])
		if err != nil {
			return err
		}
		txHash := firstArg(pos)
		if txHash == "" {
			return fmt.Errorf("usage: peth assert tx <hash> --status <success|failure>")
		}
		c, err := reg.Get(*chainName)
		if err != nil {
			return err
		}
		if len(c.RPCURLs) == 0 {
			return fmt.Errorf("no RPC URL for chain %s", c.Name)
		}
		result, err := tx.AssertTxStatus(c.RPCURLs[0], txHash, *status)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s\n", result.Message)
		if !result.Passed {
			return fmt.Errorf("assertion failed")
		}
		return nil

	case "chain":
		assertFs := flag.NewFlagSet("assert chain", flag.ContinueOnError)
		id := assertFs.Uint64("id", 0, "Expected chain ID")
		chainName := assertFs.String("chain", activeChain(activeChainPath), "Chain to check")
		if _, err := parseFlags(assertFs, args[1:]); err != nil {
			return err
		}
		if *id == 0 {
			return fmt.Errorf("usage: peth assert chain --id <chain-id>")
		}
		c, err := reg.Get(*chainName)
		if err != nil {
			return err
		}
		if len(c.RPCURLs) == 0 {
			return fmt.Errorf("no RPC URL for chain %s", c.Name)
		}
		result, err := tx.AssertChainID(c.RPCURLs[0], *id)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s\n", result.Message)
		if !result.Passed {
			return fmt.Errorf("assertion failed")
		}
		return nil

	default:
		return fmt.Errorf("unknown assert command: %s", args[0])
	}
}

// --- dApp subcommands ---

// browserState is the wallet and chain the injected provider shows to pages.
// It reads only the address, so no password is needed.
func browserState(cfg appConfig, reg *chain.Registry) (dapp.State, error) {
	ks, err := wallet.NewKeystore(cfg.walletDir)
	if err != nil {
		return dapp.State{}, err
	}
	addr, err := ks.ActiveAddress()
	if err != nil {
		return dapp.State{}, err
	}
	c, err := reg.Get(activeChain(cfg.activeChainPath))
	if err != nil {
		return dapp.State{}, err
	}
	st := dapp.State{Address: addr, ChainID: c.ID}
	if len(c.RPCURLs) > 0 {
		st.RPCURL = c.RPCURLs[0]
	}
	return st, nil
}

// newApprover unlocks the active wallet to answer provider requests. A chain
// switch requested by the dApp becomes the active chain.
func newApprover(b client.Pinchtab, makeKeystore func() (*wallet.Keystore, error), reg *chain.Registry, activeChainPath string) (*dapp.Approver, error) {
	ks, err := makeKeystore()
	if err != nil {
		return nil, err
	}
	key, err := ks.Active()
	if err != nil {
		return nil, err
	}
	c, err := reg.Get(activeChain(activeChainPath))
	if err != nil {
		return nil, err
	}
	return &dapp.Approver{
		Key: key.PrivateKey, Address: key.Address, Chain: c, Browser: b, Chains: reg,
		OnSwitch: func(c *chain.Chain) error { return writeActiveChain(activeChainPath, c) },
	}, nil
}

func runDapp(args []string, stdout io.Writer, b client.Pinchtab, state func() (dapp.State, error), approver func(client.Pinchtab) (*dapp.Approver, error)) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: peth dapp <connect|pending|approve>")
	}

	switch args[0] {
	case "connect":
		fs := flag.NewFlagSet("dapp connect", flag.ContinueOnError)
		buttonRef := fs.String("ref", "", "connect button ref (e.g. e151); skips auto-detection")
		timeout := fs.Duration("timeout", 15*time.Second, "how long to wait for the dApp to request accounts")
		signWait := fs.Duration("sign-wait", 5*time.Second, "how long to wait for a sign-in (SIWE) request after connecting; 0 skips")
		if _, err := parseFlags(fs, args[1:]); err != nil {
			return err
		}
		st, err := state()
		if err != nil {
			return err
		}
		if err := dapp.NewConnector(b, st).Connect(*buttonRef, *timeout); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Connected wallet %s to dApp\n", st.Address)
		// Many dApps ask for a sign-in message right after connecting. Only
		// personal_sign is answered here; anything else waits for 'dapp approve'.
		if *signWait > 0 {
			_, err = approveRequests(b, approver, *signWait, false, "personal_sign", stdout)
		}
		return err

	case "pending":
		reqs, err := dapp.Pending(b)
		if err != nil {
			return err
		}
		for _, r := range reqs {
			fmt.Fprintf(stdout, "%d  %s  %s  %s\n", r.ID, r.Method, r.Origin, compactParams(r.Params))
		}
		return nil

	case "approve":
		fs := flag.NewFlagSet("dapp approve", flag.ContinueOnError)
		timeout := fs.Duration("timeout", 30*time.Second, "how long to wait for a request")
		reject := fs.Bool("reject", false, "reject the requests instead of approving them")
		if _, err := parseFlags(fs, args[1:]); err != nil {
			return err
		}
		n, err := approveRequests(b, approver, *timeout, *reject, "", stdout)
		if err == nil && n == 0 {
			err = fmt.Errorf("no wallet requests from the page within %s", *timeout)
		}
		return err

	default:
		return fmt.Errorf("unknown dapp command: %s", args[0])
	}
}

// approveRequests waits up to timeout for wallet requests (only method, if
// set), then answers every one waiting and returns how many it answered. The
// wallet is unlocked only when there is something to sign.
func approveRequests(b client.Pinchtab, newApprover func(client.Pinchtab) (*dapp.Approver, error), timeout time.Duration, reject bool, method string, stdout io.Writer) (int, error) {
	var a *dapp.Approver
	for deadline := time.Now().Add(timeout); ; time.Sleep(300 * time.Millisecond) {
		reqs, err := dapp.Pending(b)
		if err != nil {
			return 0, err
		}
		n := 0
		for _, r := range reqs {
			if method != "" && r.Method != method {
				continue
			}
			n++
			desc := fmt.Sprintf("%s %s from %s", r.Method, compactParams(r.Params), r.Origin)
			if reject {
				fmt.Fprintf(stdout, "rejected %s\n", desc)
				if err := dapp.Reject(b, r.ID, &dapp.RPCError{Code: 4001, Message: "rejected by peth"}); err != nil {
					return n, err
				}
				continue
			}
			if a == nil {
				if a, err = newApprover(b); err != nil {
					return n, err
				}
			}
			res, err := a.Handle(r)
			if err != nil {
				var rpcErr *dapp.RPCError
				if !errors.As(err, &rpcErr) {
					rpcErr = &dapp.RPCError{Code: -32603, Message: err.Error()}
				}
				fmt.Fprintf(stdout, "failed %s: %v\n", desc, err)
				if err := dapp.Reject(b, r.ID, rpcErr); err != nil {
					return n, err
				}
				continue
			}
			if res == nil {
				fmt.Fprintf(stdout, "approved %s\n", desc)
			} else {
				fmt.Fprintf(stdout, "approved %s -> %v\n", desc, res)
			}
			if err := dapp.Resolve(b, r.ID, res); err != nil {
				return n, err
			}
		}
		if n > 0 || !time.Now().Before(deadline) {
			return n, nil
		}
	}
}

func compactParams(params []json.RawMessage) string {
	out, _ := json.Marshal(params)
	return string(out)
}

// --- Script runner ---

// scriptWalletAdapter adapts wallet.Keystore to script.ScriptWallet.
type scriptWalletAdapter struct {
	ks *wallet.Keystore
}

func (a *scriptWalletAdapter) Active() (string, error) {
	key, err := a.ks.Active()
	if err != nil {
		return "", err
	}
	return key.Address, nil
}

// scriptChainAdapter adapts chain.Switcher to script.ScriptChain.
type scriptChainAdapter struct {
	switcher *chain.Switcher
}

func (a *scriptChainAdapter) Switch(nameOrID string) error {
	_, err := a.switcher.Switch(nameOrID)
	return err
}

func runScript(args []string, stdout io.Writer, makeClient func() client.Pinchtab, makeKeystore func() (*wallet.Keystore, error), makeRegistry func() *chain.Registry) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: peth run <script.yaml>")
	}

	browserClient := makeClient()

	ks, err := makeKeystore()
	if err != nil {
		return err
	}

	reg := makeRegistry()
	switcher := chain.NewSwitcher(reg, nil)

	runner := script.NewRunner(browserClient, &scriptWalletAdapter{ks}, &scriptChainAdapter{switcher})
	s, err := runner.LoadFile(args[0])
	if err != nil {
		return err
	}
	if err := runner.Run(s); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Script %q completed successfully\n", s.Name)
	return nil
}

// --- Event listener ---

func runWait(args []string, stdout io.Writer, makeRegistry func() *chain.Registry, activeChainPath string) error {
	waitFs := flag.NewFlagSet("wait", flag.ContinueOnError)
	eventName := waitFs.String("event", "", "Event signature (e.g. Transfer(address,address,uint256))")
	contract := waitFs.String("contract", "", "Contract address")
	timeout := waitFs.Duration("timeout", 30*time.Second, "Timeout duration")
	chainName := waitFs.String("chain", activeChain(activeChainPath), "Chain name or ID")
	if _, err := parseFlags(waitFs, args); err != nil {
		return err
	}
	if *eventName == "" || *contract == "" {
		return fmt.Errorf("usage: peth wait --event <signature> --contract <address> [--timeout <duration>]")
	}

	reg := makeRegistry()
	c, err := reg.Get(*chainName)
	if err != nil {
		return err
	}
	if len(c.RPCURLs) == 0 {
		return fmt.Errorf("no RPC URL for chain %s", c.Name)
	}

	listener := event.NewListener(c.RPCURLs[0])
	filter := event.EventFilter{
		ContractAddress: *contract,
		EventSignature:  *eventName,
	}
	evt, err := listener.WaitForEvent(filter, *timeout)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Event received in tx %s (block %d)\n", evt.TxHash, evt.BlockNumber)
	return nil
}

// --- Lifecycle commands ---

func pethPIDFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "peth", "pinchtab.pid")
}

// runStart launches "pinchtab server" with the peth extension loaded.
func runStart(args []string, stdout io.Writer, extensionDir string) error {
	startFs := flag.NewFlagSet("start", flag.ContinueOnError)
	headless := startFs.Bool("headless", false, "Run headless")
	port := startFs.Int("port", 9867, "Pinchtab port")
	if _, err := parseFlags(startFs, args); err != nil {
		return err
	}
	if err := dapp.WriteExtension(extensionDir); err != nil {
		return fmt.Errorf("write extension: %w", err)
	}
	// peth answers wallet requests through Pinchtab's evaluate endpoint,
	// which is off by default.
	if out, err := exec.Command("pinchtab", "config", "set", "security.allowEvaluate", "true").CombinedOutput(); err != nil {
		return fmt.Errorf("enable pinchtab evaluate: %v: %s", err, out)
	}
	fmt.Fprintln(stdout, "Enabled security.allowEvaluate in the Pinchtab config (peth signs dApp requests through it)")
	pidFile := pethPIDFile()
	if err := os.MkdirAll(filepath.Dir(pidFile), 0755); err != nil {
		return fmt.Errorf("failed to create PID directory: %w", err)
	}
	mgr := lifecycle.NewManager(&lifecycle.ExecCommander{})
	mgr.PIDFile = pidFile
	return mgr.Start(lifecycle.StartOpts{
		Headless:   *headless,
		Port:       *port,
		BinPath:    "pinchtab",
		Extensions: []string{extensionDir},
	})
}

func runStop() error {
	mgr := lifecycle.NewManager(&lifecycle.ExecCommander{})
	mgr.PIDFile = pethPIDFile()
	return mgr.Stop()
}

func runUpdate(w io.Writer) error {
	u, err := update.NewUpdater()
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "Updating peth...")
	if err := u.Run(); err != nil {
		return update.HintSudo(err)
	}
	fmt.Fprintln(w, "Updated successfully. Run 'peth version' to verify.")
	return nil
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: peth [flags] <command> [args...]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Browser Commands (pinchtab passthrough):")
	fmt.Fprintln(w, "  nav <url>              Navigate to URL")
	fmt.Fprintln(w, "  snap [-i] [-c] [-d]    Snapshot accessibility tree")
	fmt.Fprintln(w, "  click <ref>            Click element by ref")
	fmt.Fprintln(w, "  type <ref> <text>      Type into element")
	fmt.Fprintln(w, "  press <key>            Press key (Enter, Tab, Escape...)")
	fmt.Fprintln(w, "  fill <ref> <text>      Fill input directly")
	fmt.Fprintln(w, "  hover <ref>            Hover element")
	fmt.Fprintln(w, "  scroll <ref|pixels>    Scroll to element or by pixels")
	fmt.Fprintln(w, "  select <ref> <value>   Select dropdown option")
	fmt.Fprintln(w, "  focus <ref>            Focus element")
	fmt.Fprintln(w, "  text [--raw]           Extract readable text")
	fmt.Fprintln(w, "  tabs [new|close]       Manage tabs")
	fmt.Fprintln(w, "  screenshot [-o file]   Screenshot (ss still works)")
	fmt.Fprintln(w, "  eval <expression>      Evaluate JavaScript")
	fmt.Fprintln(w, "  pdf [options]          Export page as PDF")
	fmt.Fprintln(w, "  health                 Check server status")
	fmt.Fprintln(w, "  <other>                Any other pinchtab command is passed through")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Web3 Commands:")
	fmt.Fprintln(w, "  wallet create <name>   Generate new wallet")
	fmt.Fprintln(w, "  wallet import <name>   Import from key or mnemonic")
	fmt.Fprintln(w, "  wallet list            List all wallets")
	fmt.Fprintln(w, "  wallet use <name>      Set active wallet")
	fmt.Fprintln(w, "  chain list             List known chains")
	fmt.Fprintln(w, "  chain switch <name>    Switch active chain")
	fmt.Fprintln(w, "  chain add [flags]      Add custom chain")
	fmt.Fprintln(w, "  tx send [flags]        Send transaction")
	fmt.Fprintln(w, "  token approve [flags]  Approve ERC-20 spending")
	fmt.Fprintln(w, "  dapp connect [--ref]   Click the dApp's connect button and pick peth")
	fmt.Fprintln(w, "  dapp pending           List wallet requests waiting in the page")
	fmt.Fprintln(w, "  dapp approve [--reject] Sign or send what the page asked for")
	fmt.Fprintln(w, "  run <script.yaml>      Run workflow script")
	fmt.Fprintln(w, "  wait [flags]           Wait for contract event")
	fmt.Fprintln(w, "  assert [type] [flags]  Assert on-chain state")
	fmt.Fprintln(w, "  devchain [cmd]         Manage local dev chain")
	fmt.Fprintln(w, "  start [--headless]     Start Pinchtab with the peth wallet extension")
	fmt.Fprintln(w, "  stop                   Stop Pinchtab")
	fmt.Fprintln(w, "  update                 Update peth to the latest version")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Other:")
	fmt.Fprintln(w, "  version                Print version")
	fmt.Fprintln(w, "  help                   Show this help")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --host     Pinchtab host (default: localhost)")
	fmt.Fprintln(w, "  --port     Pinchtab port (default: 9867)")
	fmt.Fprintln(w, "  --token    Auth token (or PINCHTAB_TOKEN; PINCHTAB_URL overrides host/port)")
}
