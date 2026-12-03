package script

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// recorder runs no commands; it records the argv each step produces.
type recorder struct {
	argv []string
	fail string // command name that fails
}

func (r *recorder) run(args []string) error {
	r.argv = append(r.argv, strings.Join(args, " "))
	if args[0] == r.fail {
		return fmt.Errorf("%s failed", r.fail)
	}
	return nil
}

func TestStepCommands(t *testing.T) {
	tests := []struct {
		step Step
		want string
	}{
		{Step{Type: "nav", Nav: NavStep{URL: "https://app"}}, "nav https://app"},
		{Step{Type: "snap"}, "snap"},
		{Step{Type: "click", Click: ClickStep{Ref: "e5"}}, "click e5"},
		{Step{Type: "fill", Fill: FillStep{Ref: "e6", Text: "1.0"}}, "fill e6 1.0"},
		{Step{Type: "press", Press: PressStep{Key: "Enter"}}, "press Enter"},
		{Step{Type: "eval", Eval: EvalStep{Expression: "1+1"}}, "eval 1+1"},
		{Step{Type: "connect-wallet"}, "dapp connect"},
		{Step{Type: "chain", Chain: ChainStep{Name: "optimism"}}, "chain switch optimism"},
		{Step{Type: "approve-tx"}, "dapp approve"},
		{Step{Type: "approve-tx", ApproveTx: ApproveTxStep{MaxGas: "0.01"}}, "dapp approve --max-fee 0.01"},
		{Step{Type: "assert", Assert: AssertStep{Type: "balance", Args: map[string]string{"gte": "1.0", "address": "0xabc", "chain": "hardhat"}}}, "assert balance 0xabc --chain hardhat --gte 1.0"},
		{Step{Type: "assert", Assert: AssertStep{Type: "tx", Args: map[string]string{"hash": "0xfeed", "status": "success"}}}, "assert tx 0xfeed --status success"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			rec := &recorder{}
			if err := NewRunner(rec.run).RunStep(tt.step); err != nil {
				t.Fatal(err)
			}
			if len(rec.argv) != 1 || rec.argv[0] != tt.want {
				t.Errorf("argv = %q, want %q", rec.argv, tt.want)
			}
		})
	}
}

func TestRunWaitStep(t *testing.T) {
	var slept time.Duration
	r := NewRunner((&recorder{}).run)
	r.sleepFunc = func(d time.Duration) { slept = d }
	if err := r.RunStep(Step{Type: "wait", Wait: WaitStep{Seconds: 3}}); err != nil {
		t.Fatal(err)
	}
	if slept != 3*time.Second {
		t.Errorf("slept %v, want 3s", slept)
	}
}

func TestRunStopsAtFailedStep(t *testing.T) {
	rec := &recorder{fail: "click"}
	err := NewRunner(rec.run).Run(&Script{Steps: []Step{
		{Type: "nav", Nav: NavStep{URL: "https://example.com"}},
		{Type: "click", Click: ClickStep{Ref: "e1"}},
		{Type: "nav", Nav: NavStep{URL: "https://never"}},
	}})
	if err == nil || !strings.Contains(err.Error(), "step 2") {
		t.Fatalf("err = %v, want step 2 failure", err)
	}
	if len(rec.argv) != 2 {
		t.Errorf("ran %v, want stop after step 2", rec.argv)
	}
}

func TestRunUnknownStepType(t *testing.T) {
	if err := NewRunner((&recorder{}).run).RunStep(Step{Type: "unknown"}); err == nil {
		t.Fatal("expected error for unknown step type")
	}
}

func TestLoadYAML(t *testing.T) {
	yaml := []byte(`name: test-script
steps:
  - nav: https://example.com
  - click: ref:button
  - fill:
      ref: input
      text: hello
  - connect-wallet:
  - chain: optimism
  - wait: 5
  - eval: "document.title"
`)

	r := NewRunner((&recorder{}).run)
	script, err := r.LoadYAML(yaml)
	if err != nil {
		t.Fatalf("LoadYAML() error: %v", err)
	}

	if script.Name != "test-script" {
		t.Errorf("Name = %q, want %q", script.Name, "test-script")
	}

	if len(script.Steps) != 7 {
		t.Fatalf("len(Steps) = %d, want 7", len(script.Steps))
	}

	tests := []struct {
		idx      int
		stepType string
	}{
		{0, "nav"},
		{1, "click"},
		{2, "fill"},
		{3, "connect-wallet"},
		{4, "chain"},
		{5, "wait"},
		{6, "eval"},
	}

	for _, tt := range tests {
		if script.Steps[tt.idx].Type != tt.stepType {
			t.Errorf("Steps[%d].Type = %q, want %q", tt.idx, script.Steps[tt.idx].Type, tt.stepType)
		}
	}

	// Verify specific step values.
	if script.Steps[0].Nav.URL != "https://example.com" {
		t.Errorf("nav URL = %q", script.Steps[0].Nav.URL)
	}
	if script.Steps[1].Click.Ref != "ref:button" {
		t.Errorf("click ref = %q", script.Steps[1].Click.Ref)
	}
	if script.Steps[2].Fill.Ref != "input" || script.Steps[2].Fill.Text != "hello" {
		t.Errorf("fill = {%q, %q}", script.Steps[2].Fill.Ref, script.Steps[2].Fill.Text)
	}
	if script.Steps[4].Chain.Name != "optimism" {
		t.Errorf("chain = %q", script.Steps[4].Chain.Name)
	}
	if script.Steps[5].Wait.Seconds != 5 {
		t.Errorf("wait = %d", script.Steps[5].Wait.Seconds)
	}
	if script.Steps[6].Eval.Expression != "document.title" {
		t.Errorf("eval = %q", script.Steps[6].Eval.Expression)
	}
}

func TestLoadYAMLInvalidFormat(t *testing.T) {
	tests := []struct {
		name string
		yaml string
	}{
		{"missing name", "steps:\n  - nav: https://example.com\n"},
		{"invalid wait", "name: t\nsteps:\n  - wait: abc\n"},
		{"unknown step", "name: t\nsteps:\n  - bogus: value\n"},
	}

	r := NewRunner((&recorder{}).run)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := r.LoadYAML([]byte(tt.yaml))
			if err == nil {
				t.Error("expected error")
			}
		})
	}
}

func TestLoadYAMLWithComments(t *testing.T) {
	yaml := []byte(`# This is a comment
name: commented-script
steps:
  # Navigate first
  - nav: https://example.com
  - click: ref:btn
`)

	r := NewRunner((&recorder{}).run)
	script, err := r.LoadYAML(yaml)
	if err != nil {
		t.Fatalf("LoadYAML() error: %v", err)
	}

	if len(script.Steps) != 2 {
		t.Errorf("len(Steps) = %d, want 2", len(script.Steps))
	}
}

func TestLoadYAMLPressStep(t *testing.T) {
	yaml := []byte(`name: press-test
steps:
  - press: Enter
`)

	r := NewRunner((&recorder{}).run)
	script, err := r.LoadYAML(yaml)
	if err != nil {
		t.Fatalf("LoadYAML() error: %v", err)
	}

	if len(script.Steps) != 1 {
		t.Fatalf("len(Steps) = %d, want 1", len(script.Steps))
	}
	if script.Steps[0].Type != "press" || script.Steps[0].Press.Key != "Enter" {
		t.Errorf("step = %+v", script.Steps[0])
	}
}

func TestLoadYAMLBlockSteps(t *testing.T) {
	s, err := NewRunner(nil).LoadYAML([]byte(`name: blocks
steps:
  - approve-tx:
      max-gas: "0.01"
  - assert:
      type: balance
      address: 0xabc
      gte: "1.0"
`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, step := range s.Steps {
		args, err := stepArgs(step)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.Join(args, " "))
	}
	if want := "dapp approve --max-fee 0.01|assert balance 0xabc --gte 1.0"; strings.Join(got, "|") != want {
		t.Errorf("got %q, want %q", strings.Join(got, "|"), want)
	}
}

func TestLoadFileMissing(t *testing.T) {
	if _, err := NewRunner(nil).LoadFile(t.TempDir() + "/nope.yaml"); err == nil {
		t.Error("expected error for a missing file")
	}
}
