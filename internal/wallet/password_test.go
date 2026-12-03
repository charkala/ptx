package wallet

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestDefaultPassword(t *testing.T) {
	tests := []struct {
		name      string
		env       *string // nil means unset
		tty       bool
		ttyInputs []string
		confirm   bool
		want      string
		wantErr   string
	}{
		{name: "env_set", env: new("s3cret"), want: "s3cret"},
		{name: "env_set_empty", env: new(""), tty: true, want: ""},
		{name: "env_wins_over_tty", env: new("env"), tty: true, ttyInputs: []string{"tty"}, want: "env"},
		{name: "tty_prompt", tty: true, ttyInputs: []string{"typed"}, want: "typed"},
		{name: "tty_confirm_match", tty: true, confirm: true, ttyInputs: []string{"pw", "pw"}, want: "pw"},
		{name: "tty_confirm_mismatch", tty: true, confirm: true, ttyInputs: []string{"pw", "other"}, wantErr: "do not match"},
		{name: "no_env_no_tty", wantErr: "PETH_PASSWORD"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != nil {
				t.Setenv("PETH_PASSWORD", *tc.env)
			} else {
				t.Setenv("PETH_PASSWORD", "")
				os.Unsetenv("PETH_PASSWORD")
			}
			origTTY, origRead := stdinIsTerminal, readTerminalPassword
			t.Cleanup(func() { stdinIsTerminal, readTerminalPassword = origTTY, origRead })
			stdinIsTerminal = func() bool { return tc.tty }
			inputs := append([]string(nil), tc.ttyInputs...)
			readTerminalPassword = func(prompt string) (string, error) {
				if !strings.Contains(prompt, "w1") {
					t.Errorf("prompt %q does not name the wallet", prompt)
				}
				if len(inputs) == 0 {
					return "", errors.New("unexpected prompt")
				}
				s := inputs[0]
				inputs = inputs[1:]
				return s, nil
			}

			got, err := defaultPassword("w1", tc.confirm)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("defaultPassword: %v", err)
			}
			if got != tc.want {
				t.Errorf("password = %q, want %q", got, tc.want)
			}
		})
	}
}

//go:fix inline
func ptr(s string) *string { return new(s) }
