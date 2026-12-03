package wallet

import (
	"os"
	"testing"
)

const testPassword = "test-password"

// TestMain makes keystore tests fast and non-interactive: a fixed password and
// light scrypt params. Individual tests override PasswordFunc as needed.
func TestMain(m *testing.M) {
	PasswordFunc = func(string, bool) (string, error) { return testPassword, nil }
	scryptN = 1 << 10
	os.Exit(m.Run())
}

// withPassword swaps PasswordFunc for the duration of a test.
func withPassword(t *testing.T, f func(name string, confirm bool) (string, error)) {
	t.Helper()
	orig := PasswordFunc
	PasswordFunc = f
	t.Cleanup(func() { PasswordFunc = orig })
}
