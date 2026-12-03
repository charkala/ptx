// Package event provides blockchain event listening and filtering.
package event

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/sha3"
)

// EventFilter describes which on-chain events to listen for.
type EventFilter struct {
	ContractAddress string
	EventSignature  string
	Topics          []string
}

// Event represents an on-chain log event.
type Event struct {
	Address     string
	Topics      []string
	Data        []byte
	BlockNumber uint64
	TxHash      string
}

// Listener polls an EVM JSON-RPC endpoint for log events.
type Listener struct {
	rpcURL       string
	httpClient   *http.Client
	pollInterval time.Duration
}

// NewListener creates a new Listener for the given RPC URL.
func NewListener(rpcURL string) *Listener {
	return &Listener{
		rpcURL:       rpcURL,
		httpClient:   &http.Client{Timeout: 10 * time.Second},
		pollInterval: 2 * time.Second,
	}
}

// Subscribe starts polling for events matching the filter.
// Returns an event channel and a cancel function to stop polling.
func (l *Listener) Subscribe(filter EventFilter) (<-chan Event, func(), error) {
	ch := make(chan Event, 16)
	var once sync.Once
	done := make(chan struct{})

	cancel := func() {
		once.Do(func() {
			close(done)
		})
	}

	go func() {
		defer close(ch)
		// Poll [from, head] each round and move from past head, so logs in
		// blocks mined between polls are not skipped. Start at the head
		// seen on the first poll.
		var from uint64
		started := false
		for {
			if head, err := l.blockNumber(); err == nil {
				if !started {
					from, started = head, true
				}
				if head >= from {
					if events, err := l.getLogs(filter, hexBlock(from), hexBlock(head)); err == nil {
						for _, evt := range events {
							select {
							case ch <- evt:
							case <-done:
								return
							}
						}
						from = head + 1
					}
				}
			}

			select {
			case <-done:
				return
			case <-time.After(l.pollInterval):
			}
		}
	}()

	return ch, cancel, nil
}

// WaitForEvent blocks until an event matching the filter is received or timeout expires.
func (l *Listener) WaitForEvent(filter EventFilter, timeout time.Duration) (*Event, error) {
	ch, cancel, err := l.Subscribe(filter)
	if err != nil {
		return nil, err
	}
	defer cancel()

	select {
	case evt, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("event channel closed")
		}
		return &evt, nil
	case <-time.After(timeout):
		return nil, fmt.Errorf("timeout waiting for event after %v", timeout)
	}
}

// EventSignatureHash computes topic0 (keccak256) from an event signature.
func EventSignatureHash(sig string) string {
	h := sha3.NewLegacyKeccak256()
	h.Write([]byte(sig))
	return "0x" + hex.EncodeToString(h.Sum(nil))
}

func hexBlock(n uint64) string { return "0x" + strconv.FormatUint(n, 16) }

// --- JSON-RPC helpers ---

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
	ID      int    `json:"id"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error,omitempty"`
	ID      int             `json:"id"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type logEntry struct {
	Address     string   `json:"address"`
	Topics      []string `json:"topics"`
	Data        string   `json:"data"`
	BlockNumber string   `json:"blockNumber"`
	TxHash      string   `json:"transactionHash"`
}

// call sends one JSON-RPC request and returns its result.
func (l *Listener) call(method string, params ...any) (json.RawMessage, error) {
	if params == nil {
		params = []any{}
	}
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: params, ID: 1})
	if err != nil {
		return nil, err
	}
	resp, err := l.httpClient.Post(l.rpcURL, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("rpc request: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	var rpcResp rpcResponse
	if err := json.Unmarshal(respBody, &rpcResp); err != nil {
		return nil, fmt.Errorf("parse rpc response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}

func (l *Listener) blockNumber() (uint64, error) {
	raw, err := l.call("eth_blockNumber")
	if err != nil {
		return 0, err
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, fmt.Errorf("parse block number: %w", err)
	}
	return parseHexUint64(s), nil
}

// getLogs calls eth_getLogs for blocks [fromBlock, toBlock].
func (l *Listener) getLogs(filter EventFilter, fromBlock, toBlock string) ([]Event, error) {
	topics := make([]any, 0)
	if filter.EventSignature != "" {
		topics = append(topics, EventSignatureHash(filter.EventSignature))
	} else {
		for _, t := range filter.Topics {
			topics = append(topics, t)
		}
	}

	filterObj := map[string]any{"fromBlock": fromBlock, "toBlock": toBlock}
	if filter.ContractAddress != "" {
		filterObj["address"] = filter.ContractAddress
	}
	if len(topics) > 0 {
		filterObj["topics"] = topics
	}

	raw, err := l.call("eth_getLogs", filterObj)
	if err != nil {
		return nil, err
	}

	var logs []logEntry
	if err := json.Unmarshal(raw, &logs); err != nil {
		return nil, fmt.Errorf("parse logs: %w", err)
	}

	events := make([]Event, 0, len(logs))
	for _, log := range logs {
		bn := parseHexUint64(log.BlockNumber)
		dataBytes, _ := hex.DecodeString(strings.TrimPrefix(log.Data, "0x"))

		events = append(events, Event{
			Address:     log.Address,
			Topics:      log.Topics,
			Data:        dataBytes,
			BlockNumber: bn,
			TxHash:      log.TxHash,
		})
	}

	return events, nil
}

// parseHexUint64 parses a 0x-prefixed hex string to uint64.
func parseHexUint64(s string) uint64 {
	s = strings.TrimPrefix(s, "0x")
	n, _ := strconv.ParseUint(s, 16, 64)
	return n
}
