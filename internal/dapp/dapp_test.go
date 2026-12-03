package dapp

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charkala/peth/internal/chain"
	"github.com/charkala/peth/internal/ethcrypto"
	"github.com/charkala/peth/internal/wallet"
)

// fakeBrowser answers eval calls through a function and records actions.
type fakeBrowser struct {
	evals  []string
	clicks []string
	snaps  []string // returned in order, last one repeats
	eval   func(js string) (string, error)
}

func (f *fakeBrowser) Nav(string) error          { return nil }
func (f *fakeBrowser) Fill(string, string) error { return nil }
func (f *fakeBrowser) Click(ref string) error    { f.clicks = append(f.clicks, ref); return nil }
func (f *fakeBrowser) Snap() (string, error) {
	if len(f.snaps) == 0 {
		return `{"nodes":[]}`, nil
	}
	s := f.snaps[0]
	if len(f.snaps) > 1 {
		f.snaps = f.snaps[1:]
	}
	return s, nil
}
func (f *fakeBrowser) Eval(js string) (string, error) {
	f.evals = append(f.evals, js)
	if f.eval != nil {
		return f.eval(js)
	}
	return "ok", nil
}

// anvil account 0
var (
	testKey, _ = hex.DecodeString("ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80")
	testAddr   = "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"
)

func TestWriteExtension(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ext")
	if err := WriteExtension(dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"manifest.json", "provider.js", "relay.js", "background.js"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	var m map[string]any
	data, _ := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err := json.Unmarshal(data, &m); err != nil || m["manifest_version"] != float64(3) {
		t.Errorf("manifest: %v %v", err, m["manifest_version"])
	}
}

func TestSetStateNeedsExtension(t *testing.T) {
	b := &fakeBrowser{eval: func(string) (string, error) { return "missing", nil }}
	err := SetState(b, State{Address: testAddr, ChainID: 1, RPCURL: "http://x"})
	if err == nil || !strings.Contains(err.Error(), "extension") {
		t.Fatalf("err = %v, want extension hint", err)
	}

	b = &fakeBrowser{}
	if err := SetState(b, State{Address: testAddr, ChainID: 10, RPCURL: "http://x"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.evals[0], `"chainId":10`) || !strings.Contains(b.evals[0], testAddr) {
		t.Errorf("eval = %s", b.evals[0])
	}
}

func TestPending(t *testing.T) {
	b := &fakeBrowser{eval: func(string) (string, error) {
		return `[{"id":3,"method":"personal_sign","params":["0x6869","0xabc"],"origin":"https://app"}]`, nil
	}}
	reqs, err := Pending(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 1 || reqs[0].ID != 3 || reqs[0].Method != "personal_sign" || reqs[0].Origin != "https://app" {
		t.Errorf("reqs = %+v", reqs)
	}

	b.eval = func(string) (string, error) { return "null", nil }
	if reqs, err := Pending(b); err != nil || len(reqs) != 0 {
		t.Errorf("no extension: reqs=%v err=%v", reqs, err)
	}
}

func req(t *testing.T, method string, params ...any) Request {
	t.Helper()
	r := Request{ID: 1, Method: method}
	for _, p := range params {
		raw, _ := json.Marshal(p)
		r.Params = append(r.Params, raw)
	}
	return r
}

func TestApprovePersonalSign(t *testing.T) {
	a := &Approver{Key: testKey, Address: testAddr}
	for name, msg := range map[string]string{"hex": "0x" + hex.EncodeToString([]byte("hello peth")), "utf8": "hello peth"} {
		t.Run(name, func(t *testing.T) {
			got, err := a.Handle(req(t, "personal_sign", msg, testAddr))
			if err != nil {
				t.Fatal(err)
			}
			want, _ := wallet.PersonalSign(testKey, "hello peth")
			if got != want {
				t.Errorf("sig = %v, want %s", got, want)
			}
		})
	}
}

func TestApproveSignTypedData(t *testing.T) {
	typed := `{"types":{"EIP712Domain":[{"name":"name","type":"string"},{"name":"chainId","type":"uint256"}],"Msg":[{"name":"text","type":"string"}]},"primaryType":"Msg","domain":{"name":"peth","chainId":1},"message":{"text":"hi"}}`
	a := &Approver{Key: testKey, Address: testAddr}
	got, err := a.Handle(req(t, "eth_signTypedData_v4", testAddr, typed))
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := ethcrypto.HashTypedData([]byte(typed))
	sig, _ := ethcrypto.Sign(hash, testKey)
	sig[64] += 27
	if want := "0x" + hex.EncodeToString(sig); got != want {
		t.Errorf("sig = %v, want %s", got, want)
	}
}

func TestApproveSendTransaction(t *testing.T) {
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		json.NewDecoder(r.Body).Decode(&m)
		res := map[string]string{
			"eth_getTransactionCount": `"0x0"`, "eth_estimateGas": `"0x5208"`,
			"eth_gasPrice": `"0x3b9aca00"`, "eth_sendRawTransaction": `"0xfeed"`,
		}[m.Method]
		if m.Method == "eth_sendRawTransaction" {
			raw = string(m.Params[0])
		}
		if res == "" {
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"nope"}}`)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":%s}`, res)
	}))
	defer srv.Close()

	a := &Approver{Key: testKey, Address: testAddr, Chain: &chain.Chain{ID: 31337, RPCURLs: []string{srv.URL}}}
	got, err := a.Handle(req(t, "eth_sendTransaction", map[string]string{
		"from": strings.ToLower(testAddr), "to": "0x70997970c51812dc3a010c7d01b50e0d17dc79c8", "value": "0xde0b6b3a7640000", "data": "0x",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got != "0xfeed" || raw == "" {
		t.Errorf("hash = %v, raw tx sent = %q", got, raw)
	}

	_, err = a.Handle(req(t, "eth_sendTransaction", map[string]string{"from": "0x70997970c51812dc3a010c7d01b50e0d17dc79c8", "to": testAddr}))
	if err == nil {
		t.Error("expected error when from is not the active wallet")
	}

	// 21000 gas * 1.2 gwei is over a 1 gwei cap: refuse without sending.
	raw = ""
	a.MaxFee = big.NewInt(1e9)
	_, err = a.Handle(req(t, "eth_sendTransaction", map[string]string{"to": "0x70997970c51812dc3a010c7d01b50e0d17dc79c8"}))
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != 4001 || raw != "" {
		t.Errorf("over cap: err = %v, raw = %q", err, raw)
	}
}

func TestApproveSwitchChain(t *testing.T) {
	reg := chain.NewRegistry()
	b := &fakeBrowser{}
	var switched *chain.Chain
	a := &Approver{Key: testKey, Address: testAddr, Browser: b, Chains: reg, OnSwitch: func(c *chain.Chain) error { switched = c; return nil }}

	if _, err := a.Handle(req(t, "wallet_switchEthereumChain", map[string]string{"chainId": "0xa"})); err != nil {
		t.Fatal(err)
	}
	if switched == nil || switched.ID != 10 || a.Chain.ID != 10 {
		t.Fatalf("switched = %+v", switched)
	}
	if len(b.evals) == 0 || !strings.Contains(b.evals[len(b.evals)-1], `"chainId":10`) {
		t.Errorf("state not pushed: %v", b.evals)
	}

	_, err := a.Handle(req(t, "wallet_switchEthereumChain", map[string]string{"chainId": "0x7a6a1"}))
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != 4902 {
		t.Errorf("unknown chain err = %v, want code 4902", err)
	}
}

func TestApproveUnsupported(t *testing.T) {
	_, err := (&Approver{}).Handle(req(t, "eth_signTransaction"))
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != 4200 {
		t.Errorf("err = %v, want 4200", err)
	}
}

func TestFindConnectButton(t *testing.T) {
	tests := []struct {
		name, snap, want string
	}{
		{"connect wallet beats connect", `{"nodes":[{"ref":"e1","role":"button","name":"Connect"},{"ref":"e2","role":"button","name":"Connect Wallet"}]}`, "e2"},
		{"sign in", `{"nodes":[{"ref":"e1","role":"link","name":"Docs"},{"ref":"e7","role":"button","name":"Sign in"}]}`, "e7"},
		{"testid", `{"nodes":[{"ref":"e4","role":"button","name":"","testid":"connect-wallet"}]}`, "e4"},
		{"skips disabled and non-buttons", `{"nodes":[{"ref":"e1","role":"heading","name":"Connect"},{"ref":"e2","role":"button","name":"Connect","disabled":true}]}`, ""},
		{"not json", `e1:button "Connect"`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := findNode(tt.snap, connectPatterns); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestConnectPicksWalletInModal(t *testing.T) {
	b := &fakeBrowser{
		snaps: []string{
			`{"nodes":[{"ref":"e1","role":"button","name":"Connect Wallet"}]}`,
			`{"nodes":[{"ref":"e9","role":"button","name":"WalletConnect"},{"ref":"e8","role":"button","name":"peth"}]}`,
		},
	}
	b.eval = func(js string) (string, error) {
		if strings.Contains(js, "requested()") {
			return fmt.Sprint(len(b.clicks) >= 2), nil // the dApp asks once the wallet is picked
		}
		return "ok", nil
	}
	c := NewConnector(b, State{Address: testAddr, ChainID: 1, RPCURL: "http://x"})
	c.poll = time.Millisecond
	if err := c.Connect("", time.Second); err != nil {
		t.Fatal(err)
	}
	if strings.Join(b.clicks, ",") != "e1,e8" {
		t.Errorf("clicks = %v", b.clicks)
	}
}

func TestConnectNoButton(t *testing.T) {
	c := NewConnector(&fakeBrowser{}, State{Address: testAddr, ChainID: 1})
	if err := c.Connect("", time.Second); err == nil || !strings.Contains(err.Error(), "--ref") {
		t.Errorf("err = %v", err)
	}
}
