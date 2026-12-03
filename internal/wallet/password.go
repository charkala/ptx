package wallet

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/term"
)

// PasswordEnv is the environment variable read for the keystore password.
const PasswordEnv = "PETH_PASSWORD"

// PasswordFunc returns the keystore password for the named wallet. confirm is
// true when the password will encrypt a new file, so an interactive prompt
// asks twice. Replace it to supply passwords another way (tests, MCP, etc.).
var PasswordFunc = defaultPassword

var (
	stdinIsTerminal      = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	readTerminalPassword = func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
)

// defaultPassword reads PETH_PASSWORD if set (an empty value means an empty
// password), else prompts on the terminal without echo, else fails.
func defaultPassword(name string, confirm bool) (string, error) {
	if pw, ok := os.LookupEnv(PasswordEnv); ok {
		return pw, nil
	}
	if !stdinIsTerminal() {
		return "", fmt.Errorf("wallet %q needs a password: set %s (no terminal to prompt on)", name, PasswordEnv)
	}
	pw, err := readTerminalPassword(fmt.Sprintf("Password for wallet %q: ", name))
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}
	if confirm {
		again, err := readTerminalPassword(fmt.Sprintf("Repeat password for wallet %q: ", name))
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		if again != pw {
			return "", errors.New("passwords do not match")
		}
	}
	return pw, nil
}
