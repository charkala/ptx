// Package dapp connects the peth wallet to dApps running in a Pinchtab browser.
//
// The browser loads a small MV3 extension (see extension/) that injects an
// EIP-1193 provider at document_start and announces it via EIP-6963. Requests
// that need the private key wait in a queue in the page; peth reads and
// answers them through Pinchtab eval, so keys never enter the browser.
package dapp

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed extension
var extensionFS embed.FS

// WriteExtension writes the unpacked extension into dir, replacing old files.
func WriteExtension(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fs.WalkDir(extensionFS, "extension", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := extensionFS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, d.Name()), data, 0o644)
	})
}

// BrowserClient is the subset of the Pinchtab client the dapp package uses.
type BrowserClient interface {
	Nav(url string) error
	Snap() (string, error)
	Click(ref string) error
	Fill(ref, text string) error
	Eval(js string) (string, error)
}

// State is what the provider exposes to the page.
type State struct {
	Address string `json:"address"`
	ChainID uint64 `json:"chainId"`
	RPCURL  string `json:"rpcUrl"`
}

// Request is a provider call waiting for peth.
type Request struct {
	ID     int               `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
	Origin string            `json:"origin"`
}

// RPCError is an EIP-1193 error returned to the page.
type RPCError struct {
	Code    int
	Message string
}

func (e *RPCError) Error() string { return fmt.Sprintf("%s (code %d)", e.Message, e.Code) }

// errNoExtension explains the usual cause of a page without window.__peth.
var errNoExtension = fmt.Errorf("peth extension not loaded in this page: start the browser with 'peth start'")

// SetState pushes wallet and chain state to the page and the extension, which
// keeps it for every later page load. Changing the chain emits chainChanged.
func SetState(b BrowserClient, s State) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	out, err := b.Eval(fmt.Sprintf(`window.__peth ? window.__peth.setState(%s) : "missing"`, data))
	if err != nil {
		return err
	}
	if out == "missing" {
		return errNoExtension
	}
	return nil
}

// Pending returns the requests waiting for peth. A page without the
// extension has none.
func Pending(b BrowserClient) ([]Request, error) {
	out, err := b.Eval(`window.__peth ? window.__peth.pending() : "[]"`)
	if err != nil {
		return nil, err
	}
	var reqs []Request
	if out == "" || out == "null" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(out), &reqs); err != nil {
		return nil, fmt.Errorf("parse pending requests: %w", err)
	}
	return reqs, nil
}

// Resolve answers request id with result.
func Resolve(b BrowserClient, id int, result any) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = b.Eval(fmt.Sprintf(`window.__peth.resolve(%d, %s)`, id, data))
	return err
}

// Reject fails request id with an EIP-1193 error.
func Reject(b BrowserClient, id int, e *RPCError) error {
	msg, _ := json.Marshal(e.Message)
	_, err := b.Eval(fmt.Sprintf(`window.__peth.reject(%d, %d, %s)`, id, e.Code, msg))
	return err
}
