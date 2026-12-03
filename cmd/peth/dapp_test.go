package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charkala/peth/internal/client"
)

// fakePinchtab stands in for the browser. eval answers window.__peth calls.
type fakePinchtab struct {
	evals  []string
	clicks []string
	snap   string
	eval   func(js string) string
}

func (f *fakePinchtab) Health() (*client.HealthResponse, error) { return &client.HealthResponse{}, nil }
func (f *fakePinchtab) Nav(string) error                        { return nil }
func (f *fakePinchtab) Fill(string, string) error               { return nil }
func (f *fakePinchtab) Press(string) error                      { return nil }
func (f *fakePinchtab) Snap() (string, error)                   { return f.snap, nil }
func (f *fakePinchtab) Click(ref string) error                  { f.clicks = append(f.clicks, ref); return nil }
func (f *fakePinchtab) Eval(js string) (string, error) {
	f.evals = append(f.evals, js)
	if f.eval != nil {
		return f.eval(js), nil
	}
	return "ok", nil
}

const anvilKey = "0xac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"

// withWallet returns a config with the anvil #0 key imported and active.
func withWallet(t *testing.T, b *fakePinchtab) appConfig {
	t.Helper()
	cfg := testConfig(t)
	cfg.browser = b
	for _, args := range [][]string{{"wallet", "import", "w", anvilKey}, {"wallet", "use", "w"}} {
		if err := run(args, &bytes.Buffer{}, &bytes.Buffer{}, noopPassthrough, cfg); err != nil {
			t.Fatal(err)
		}
	}
	b.evals = nil
	return cfg
}

func TestNavSyncsWalletState(t *testing.T) {
	b := &fakePinchtab{}
	cfg := withWallet(t, b)
	var navved string
	pass := func(cmd string, args []string) error { navved = cmd + " " + strings.Join(args, " "); return nil }
	if err := run([]string{"nav", "https://app"}, &bytes.Buffer{}, &bytes.Buffer{}, pass, cfg); err != nil {
		t.Fatal(err)
	}
	if navved != "nav https://app" {
		t.Errorf("passthrough = %q", navved)
	}
	if len(b.evals) != 1 || !strings.Contains(b.evals[0], `"chainId":1,`) || !strings.Contains(b.evals[0], "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266") {
		t.Errorf("evals = %v", b.evals)
	}
}

func TestNavWarnsWithoutExtension(t *testing.T) {
	b := &fakePinchtab{eval: func(string) string { return "missing" }}
	cfg := withWallet(t, b)
	var stderr bytes.Buffer
	if err := run([]string{"nav", "https://app"}, &bytes.Buffer{}, &stderr, noopPassthrough, cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "peth start") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestChainSwitchSyncsBrowser(t *testing.T) {
	b := &fakePinchtab{}
	cfg := withWallet(t, b)
	if err := run([]string{"chain", "switch", "optimism"}, &bytes.Buffer{}, &bytes.Buffer{}, noopPassthrough, cfg); err != nil {
		t.Fatal(err)
	}
	if len(b.evals) != 1 || !strings.Contains(b.evals[0], `"chainId":10,`) {
		t.Errorf("evals = %v", b.evals)
	}
}

func TestDappConnect(t *testing.T) {
	b := &fakePinchtab{snap: `{"nodes":[{"ref":"e3","role":"button","name":"Connect Wallet"}]}`}
	b.eval = func(js string) string {
		switch {
		case strings.Contains(js, "requested()"):
			return "true"
		case strings.Contains(js, "pending()"):
			return "[]"
		}
		return "ok"
	}
	cfg := withWallet(t, b)
	var stdout bytes.Buffer
	if err := run([]string{"dapp", "connect", "--sign-wait", "1ms"}, &stdout, &bytes.Buffer{}, noopPassthrough, cfg); err != nil {
		t.Fatal(err)
	}
	if strings.Join(b.clicks, ",") != "e3" || !strings.Contains(stdout.String(), "Connected") {
		t.Errorf("clicks = %v, stdout = %q", b.clicks, stdout.String())
	}
}

func TestDappApprove(t *testing.T) {
	served := false
	b := &fakePinchtab{}
	b.eval = func(js string) string {
		if strings.Contains(js, "pending()") {
			if served {
				return "[]"
			}
			served = true
			return `[{"id":7,"method":"personal_sign","params":["0x6869","0xf39f"],"origin":"https://app"},{"id":8,"method":"eth_sign","params":[],"origin":"https://app"}]`
		}
		return "ok"
	}
	cfg := withWallet(t, b)
	var stdout bytes.Buffer
	if err := run([]string{"dapp", "approve", "--timeout", "1s"}, &stdout, &bytes.Buffer{}, noopPassthrough, cfg); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(b.evals, "\n")
	if !strings.Contains(all, "window.__peth.resolve(7, \"0x") || !strings.Contains(all, "window.__peth.reject(8, 4200,") {
		t.Errorf("evals = %s", all)
	}
	if !strings.Contains(stdout.String(), "personal_sign") {
		t.Errorf("stdout = %q", stdout.String())
	}

	// --reject answers everything with 4001; nothing pending is an error.
	b.evals, served = nil, false
	if err := run([]string{"dapp", "approve", "--reject", "--timeout", "1s"}, &bytes.Buffer{}, &bytes.Buffer{}, noopPassthrough, cfg); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(b.evals, "\n"); !strings.Contains(all, "reject(7, 4001,") {
		t.Errorf("evals = %s", all)
	}
	if err := run([]string{"dapp", "approve", "--timeout", "1ms"}, &bytes.Buffer{}, &bytes.Buffer{}, noopPassthrough, cfg); err == nil {
		t.Error("expected error when nothing is pending")
	}
}

func TestDappPending(t *testing.T) {
	b := &fakePinchtab{eval: func(string) string {
		return `[{"id":2,"method":"eth_sendTransaction","params":[{"to":"0x1"}],"origin":"https://app"}]`
	}}
	cfg := testConfig(t)
	cfg.browser = b
	var stdout bytes.Buffer
	if err := run([]string{"dapp", "pending"}, &stdout, &bytes.Buffer{}, noopPassthrough, cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `2  eth_sendTransaction  https://app  [{"to":"0x1"}]`) {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestRunScriptUsesCommands(t *testing.T) {
	cfg := testConfig(t)
	path := filepath.Join(t.TempDir(), "s.yaml")
	os.WriteFile(path, []byte("name: smoke\nsteps:\n  - chain: optimism\n  - nav: https://app\n  - click: e4\n"), 0o600)
	var ran []string
	pass := func(cmd string, args []string) error { ran = append(ran, cmd+" "+strings.Join(args, " ")); return nil }
	var stdout bytes.Buffer
	if err := run([]string{"run", path}, &stdout, &bytes.Buffer{}, pass, cfg); err != nil {
		t.Fatal(err)
	}
	if strings.Join(ran, ",") != "nav https://app,click e4" {
		t.Errorf("passthrough = %v", ran)
	}
	if got := activeChain(cfg.activeChainPath); got != "optimism" {
		t.Errorf("active chain = %q", got)
	}
	if !strings.Contains(stdout.String(), `"smoke" completed`) {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestWalletSignMatchesPersonalSign(t *testing.T) {
	cfg := withWallet(t, &fakePinchtab{})
	for _, msg := range []string{"hello peth", "0x68656c6c6f2070657468"} {
		var stdout bytes.Buffer
		if err := run([]string{"wallet", "sign", "w", msg}, &stdout, &bytes.Buffer{}, noopPassthrough, cfg); err != nil {
			t.Fatal(err)
		}
		// Same signature cast verified in the e2e run.
		if want := "0x6774260119a39854013c20ec539fe5e4e6ee783d89bfdeb3ddb6362828403cc0214d0b88e10e587fffc042147b8f40b0cd034a628c9f2616892a89f3edffa77e1b"; strings.TrimSpace(stdout.String()) != want {
			t.Errorf("sign %q = %q", msg, stdout.String())
		}
	}
	if err := run([]string{"wallet", "sign", "w", "0xzz"}, &bytes.Buffer{}, &bytes.Buffer{}, noopPassthrough, cfg); err == nil {
		t.Error("expected error for bad hex")
	}
}
