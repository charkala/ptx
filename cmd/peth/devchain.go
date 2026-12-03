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
	"syscall"
	"time"

	"github.com/charkala/peth/internal/chain"
)

// devchainState is persisted so later peth invocations can reach the node.
type devchainState struct {
	PID     int    `json:"pid"`
	Tool    string `json:"tool"`
	Port    int    `json:"port"`
	ChainID uint64 `json:"chainId"`
}

func (s devchainState) devChain() *chain.DevChain {
	return chain.NewDevChain(chain.DevChainOpts{Tool: s.Tool, Port: s.Port, ChainID: s.ChainID})
}

func loadDevchainState(path string) (devchainState, error) {
	var s devchainState
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, fmt.Errorf("no devchain running (start one with: peth devchain start)")
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

func processAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}

// startDetached launches name+args in its own process group with output in logPath,
// so the node outlives this peth invocation.
var startDetached = func(name string, args []string, logPath string) (int, error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	go cmd.Wait() // reap if it dies while we wait for readiness
	return pid, nil
}

func runDevchain(args []string, stdout io.Writer, makeRegistry func() *chain.Registry, cfg appConfig) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: peth devchain <start|stop|snapshot|revert|fund>")
	}

	switch args[0] {
	case "start":
		startFs := flag.NewFlagSet("devchain start", flag.ContinueOnError)
		tool := startFs.String("tool", "anvil", "Dev chain tool: anvil|hardhat")
		port := startFs.Int("port", 8545, "RPC port")
		chainID := startFs.Uint64("chain-id", 31337, "Chain ID")
		if _, err := parseFlags(startFs, args[1:]); err != nil {
			return err
		}
		if s, err := loadDevchainState(cfg.devchainPath); err == nil && processAlive(s.PID) {
			return fmt.Errorf("devchain already running (pid %d, port %d)", s.PID, s.Port)
		}

		state := devchainState{Tool: *tool, Port: *port, ChainID: *chainID}
		dc := state.devChain()
		name, cmdArgs := dc.Command()
		logPath := filepath.Join(filepath.Dir(cfg.devchainPath), "devchain.log")
		if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
			return err
		}
		pid, err := startDetached(name, cmdArgs, logPath)
		if err != nil {
			return fmt.Errorf("start %s: %w", name, err)
		}
		state.PID = pid
		if err := dc.WaitReady(15 * time.Second); err != nil {
			syscall.Kill(-pid, syscall.SIGTERM)
			return fmt.Errorf("%w (log: %s)", err, logPath)
		}
		data, _ := json.Marshal(state)
		if err := os.WriteFile(cfg.devchainPath, data, 0600); err != nil {
			return err
		}

		reg := makeRegistry()
		if _, err := reg.AddCustom(chain.CustomChainOpts{
			Name:                 "devchain",
			RPCURL:               dc.RPCURL(),
			ChainID:              *chainID,
			NativeCurrencySymbol: "ETH",
		}); err == nil {
			_ = reg.SaveCustom(cfg.customChainsPath)
		}
		fmt.Fprintf(stdout, "Dev chain started (%s, pid %d) at %s; use --chain devchain\n", *tool, pid, dc.RPCURL())
		return nil

	case "stop":
		s, err := loadDevchainState(cfg.devchainPath)
		if err != nil {
			return err
		}
		if processAlive(s.PID) {
			if err := syscall.Kill(-s.PID, syscall.SIGTERM); err != nil {
				return fmt.Errorf("stop devchain: %w", err)
			}
		}
		os.Remove(cfg.devchainPath)
		fmt.Fprintln(stdout, "Dev chain stopped")
		return nil

	case "snapshot":
		s, err := loadDevchainState(cfg.devchainPath)
		if err != nil {
			return err
		}
		id, err := s.devChain().Snapshot()
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Snapshot: %s\n", id)
		return nil

	case "revert":
		if len(args) < 2 {
			return fmt.Errorf("usage: peth devchain revert <snapshot-id>")
		}
		s, err := loadDevchainState(cfg.devchainPath)
		if err != nil {
			return err
		}
		return s.devChain().Revert(args[1])

	case "fund":
		if len(args) < 3 {
			return fmt.Errorf("usage: peth devchain fund <address> <amount>")
		}
		s, err := loadDevchainState(cfg.devchainPath)
		if err != nil {
			return err
		}
		if err := s.devChain().FundAccount(args[1], args[2]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Funded %s with %s ETH\n", args[1], args[2])
		return nil

	default:
		return fmt.Errorf("unknown devchain command: %s", args[0])
	}
}
