package dapp

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

// Patterns tried in order; the first node matching an earlier pattern wins.
var (
	connectPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)connect[\s_-]*wallet`),
		regexp.MustCompile(`(?i)^\s*connect\s*$`),
		regexp.MustCompile(`(?i)(sign|log)[\s_-]*in`),
	}
	// Wallet entries in connect modals (RainbowKit, ConnectKit, Web3Modal, Privy...).
	walletPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bpeth\b`),
		regexp.MustCompile(`(?i)metamask`),
		regexp.MustCompile(`(?i)browser[\s_-]*wallet|injected`),
	}
)

type snapNode struct {
	Ref      string `json:"ref"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	Text     string `json:"text"`
	TestID   string `json:"testid"`
	Disabled bool   `json:"disabled"`
	Hidden   bool   `json:"hidden"`
}

// findNode returns the ref of the first clickable snapshot node matching
// patterns, or "" when none match or the snapshot is not JSON.
func findNode(snapshot string, patterns []*regexp.Regexp) string {
	var snap struct {
		Nodes []snapNode `json:"nodes"`
	}
	if json.Unmarshal([]byte(snapshot), &snap) != nil {
		return ""
	}
	for _, p := range patterns {
		for _, n := range snap.Nodes {
			if n.Disabled || n.Hidden || (n.Role != "button" && n.Role != "link" && n.Role != "menuitem") {
				continue
			}
			if p.MatchString(n.Name) || p.MatchString(n.Text) || p.MatchString(n.TestID) {
				return n.Ref
			}
		}
	}
	return ""
}

// Connector runs a dApp's connect-wallet flow.
type Connector struct {
	client BrowserClient
	state  State
	poll   time.Duration
}

// NewConnector returns a Connector that exposes state to the page.
func NewConnector(client BrowserClient, state State) *Connector {
	return &Connector{client: client, state: state, poll: 300 * time.Millisecond}
}

// Connect pushes the wallet state, clicks the connect button (buttonRef, or
// one found in the snapshot), then picks peth in the wallet modal if one
// opens. It returns once the page has requested accounts, or after timeout.
func (c *Connector) Connect(buttonRef string, timeout time.Duration) error {
	if err := SetState(c.client, c.state); err != nil {
		return err
	}
	ref := buttonRef
	if ref == "" {
		snap, err := c.client.Snap()
		if err != nil {
			return fmt.Errorf("snapshot: %w", err)
		}
		if ref = findNode(snap, connectPatterns); ref == "" {
			return fmt.Errorf("no connect button found in the page snapshot (pass --ref <ref>)")
		}
	}
	if err := c.client.Click(ref); err != nil {
		return fmt.Errorf("click connect: %w", err)
	}

	picked := false
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(c.poll) {
		if out, err := c.client.Eval(`window.__peth ? window.__peth.requested() : false`); err == nil && out == "true" {
			return nil
		}
		if picked {
			continue
		}
		snap, err := c.client.Snap()
		if err != nil {
			continue
		}
		if w := findNode(snap, walletPatterns); w != "" {
			if err := c.client.Click(w); err != nil {
				return fmt.Errorf("click wallet option: %w", err)
			}
			picked = true
		}
	}
	return fmt.Errorf("the dApp did not request accounts within %s", timeout)
}
