package dapp

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/charkala/peth/internal/chain"
	"github.com/charkala/peth/internal/ethcrypto"
	"github.com/charkala/peth/internal/tx"
	"github.com/charkala/peth/internal/wallet"
)

// Approver answers provider requests with the active wallet.
type Approver struct {
	Key     []byte
	Address string
	Chain   *chain.Chain // active chain; used for eth_sendTransaction

	Browser  BrowserClient   // receives new state after a chain switch
	Chains   *chain.Registry // resolves wallet_switchEthereumChain
	OnSwitch func(*chain.Chain) error

	MaxFee *big.Int // most a transaction may pay in fees, in wei; nil means no cap
}

// Handle signs or performs req and returns the value for the page.
func (a *Approver) Handle(req Request) (any, error) {
	switch req.Method {
	case "personal_sign":
		var msg string
		if err := param(req, 0, &msg); err != nil {
			return nil, err
		}
		data := []byte(msg)
		if b, err := hex.DecodeString(strings.TrimPrefix(msg, "0x")); err == nil && strings.HasPrefix(msg, "0x") {
			data = b
		}
		return wallet.PersonalSign(a.Key, string(data))

	case "eth_signTypedData_v4":
		if len(req.Params) < 2 {
			return nil, &RPCError{-32602, "missing typed data"}
		}
		// The typed data comes as a JSON string or, from some libraries, an object.
		typed := []byte(req.Params[1])
		var s string
		if json.Unmarshal(typed, &s) == nil {
			typed = []byte(s)
		}
		hash, err := ethcrypto.HashTypedData(typed)
		if err != nil {
			return nil, &RPCError{-32602, err.Error()}
		}
		sig, err := ethcrypto.Sign(hash, a.Key)
		if err != nil {
			return nil, err
		}
		sig[64] += 27
		return "0x" + hex.EncodeToString(sig), nil

	case "eth_sendTransaction":
		return a.sendTransaction(req)

	case "wallet_switchEthereumChain", "wallet_addEthereumChain":
		// ponytail: addEthereumChain only switches to chains peth already knows.
		var p struct {
			ChainID string `json:"chainId"`
		}
		if err := param(req, 0, &p); err != nil {
			return nil, err
		}
		id, err := strconv.ParseUint(strings.TrimPrefix(p.ChainID, "0x"), 16, 64)
		if err != nil {
			return nil, &RPCError{-32602, "bad chainId " + p.ChainID}
		}
		c, err := a.Chains.Get(strconv.FormatUint(id, 10))
		if err != nil || len(c.RPCURLs) == 0 {
			return nil, &RPCError{4902, fmt.Sprintf("unknown chain %d: add it with 'peth chain add'", id)}
		}
		if a.OnSwitch != nil {
			if err := a.OnSwitch(c); err != nil {
				return nil, err
			}
		}
		a.Chain = c
		return nil, SetState(a.Browser, State{Address: a.Address, ChainID: c.ID, RPCURL: c.RPCURLs[0]})
	}
	return nil, &RPCError{4200, "peth does not support " + req.Method}
}

func (a *Approver) sendTransaction(req Request) (any, error) {
	var p struct {
		From, To, Value, Data, Input, Gas, GasPrice, MaxFeePerGas, MaxPriorityFeePerGas, Nonce string
	}
	if err := param(req, 0, &p); err != nil {
		return nil, err
	}
	if p.From != "" && !strings.EqualFold(p.From, a.Address) {
		return nil, &RPCError{4100, "from " + p.From + " is not the active wallet"}
	}
	if a.Chain == nil || len(a.Chain.RPCURLs) == 0 {
		return nil, &RPCError{4900, "no active chain with an RPC URL"}
	}
	if p.Data == "" {
		p.Data = p.Input
	}
	data, err := hex.DecodeString(strings.TrimPrefix(p.Data, "0x"))
	if err != nil {
		return nil, &RPCError{-32602, "bad data"}
	}
	t := &tx.Transaction{
		From: a.Address, To: p.To, Value: p.Value, Data: data, ChainID: a.Chain.ID,
		GasPrice: p.GasPrice, MaxFeePerGas: p.MaxFeePerGas, MaxPriorityFeePerGas: p.MaxPriorityFeePerGas,
	}
	if t.GasLimit, err = hexUint(p.Gas); err != nil {
		return nil, err
	}
	if t.Nonce, err = hexUint(p.Nonce); err != nil {
		return nil, err
	}
	if t.Value != "" && strings.HasPrefix(t.Value, "0x") {
		v, ok := new(big.Int).SetString(t.Value[2:], 16)
		if !ok {
			return nil, &RPCError{-32602, "bad value"}
		}
		t.Value = v.String()
	}
	rpc := a.Chain.RPCURLs[0]
	if t, err = tx.Fill(rpc, a.Key, t, ""); err != nil {
		return nil, err
	}
	if fee := t.MaxFeeWei(); a.MaxFee != nil && fee.Cmp(a.MaxFee) > 0 {
		return nil, &RPCError{4001, fmt.Sprintf("fee up to %s wei is over the %s wei cap", fee, a.MaxFee)}
	}
	res, err := tx.SendTx(rpc, a.Key, t, "")
	if err != nil {
		return nil, err
	}
	return res.Hash, nil
}

func param(req Request, i int, v any) error {
	if len(req.Params) <= i {
		return &RPCError{-32602, fmt.Sprintf("%s: missing param %d", req.Method, i)}
	}
	if err := json.Unmarshal(req.Params[i], v); err != nil {
		return &RPCError{-32602, fmt.Sprintf("%s: param %d: %v", req.Method, i, err)}
	}
	return nil
}

func hexUint(s string) (uint64, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(s, "0x"), 16, 64)
	if err != nil {
		return 0, &RPCError{-32602, "bad quantity " + s}
	}
	return n, nil
}
