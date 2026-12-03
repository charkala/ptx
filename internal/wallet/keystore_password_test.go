package wallet

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const anvil0Hex = "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"
const anvil0Addr = "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"

func failingPassword(t *testing.T) func(string, bool) (string, error) {
	return func(name string, _ bool) (string, error) {
		t.Errorf("PasswordFunc called for %q, should not need a password", name)
		return "", errors.New("no password")
	}
}

func TestKeystoreWrongPassword(t *testing.T) {
	ks, _ := NewKeystore(t.TempDir())
	if _, err := ks.Import("w", anvil0Hex); err != nil {
		t.Fatal(err)
	}
	withPassword(t, func(string, bool) (string, error) { return "nope", nil })
	if _, err := ks.Get("w"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("Get err = %v, want ErrWrongPassword", err)
	}
}

func TestKeystorePasswordErrorBlocksCreate(t *testing.T) {
	dir := t.TempDir()
	ks, _ := NewKeystore(dir)
	withPassword(t, func(string, bool) (string, error) { return "", errors.New("set PETH_PASSWORD") })
	if _, err := ks.Create("w"); err == nil || !strings.Contains(err.Error(), "PETH_PASSWORD") {
		t.Errorf("Create err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "w.json")); !os.IsNotExist(err) {
		t.Error("file written without a password")
	}
}

func TestKeystoreConfirmFlag(t *testing.T) {
	ks, _ := NewKeystore(t.TempDir())
	var calls []bool
	withPassword(t, func(_ string, confirm bool) (string, error) {
		calls = append(calls, confirm)
		return "pw", nil
	})
	if _, err := ks.Import("w", anvil0Hex); err != nil {
		t.Fatal(err)
	}
	if _, err := ks.Get("w"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || !calls[0] || calls[1] {
		t.Errorf("confirm flags = %v, want [true false]", calls)
	}
}

func TestKeystoreListAndActiveAddressNeedNoPassword(t *testing.T) {
	dir := t.TempDir()
	ks, _ := NewKeystore(dir)
	if _, err := ks.Import("anvil", anvil0Hex); err != nil {
		t.Fatal(err)
	}
	if err := ks.Use("anvil"); err != nil {
		t.Fatal(err)
	}
	withPassword(t, failingPassword(t))

	keys, err := ks.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0].Name != "anvil" || keys[0].Address != anvil0Addr || keys[0].CreatedAt.IsZero() {
		t.Errorf("List = %+v", keys[0])
	}
	addr, err := ks.ActiveAddress()
	if err != nil {
		t.Fatal(err)
	}
	if addr != anvil0Addr {
		t.Errorf("ActiveAddress = %s, want %s", addr, anvil0Addr)
	}
}

func TestKeystoreActiveAddressNoActive(t *testing.T) {
	ks, _ := NewKeystore(t.TempDir())
	if _, err := ks.ActiveAddress(); err == nil {
		t.Error("ActiveAddress should fail with no active wallet")
	}
}

func TestKeystoreLoadsCastFile(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("testdata", "cast-anvil0.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "from-cast.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	ks, _ := NewKeystore(dir)
	withPassword(t, func(string, bool) (string, error) { return "peth-test", nil })

	key, err := ks.Get("from-cast")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if key.Name != "from-cast" || key.Address != anvil0Addr || bytesHex(key.PrivateKey) != anvil0Hex {
		t.Errorf("key = %s %s", key.Name, key.Address)
	}

	// Get backfills the address so List works without a password next time.
	withPassword(t, failingPassword(t))
	keys, _ := ks.List()
	if len(keys) != 1 || keys[0].Address != anvil0Addr {
		t.Errorf("List after Get = %+v", keys)
	}
}

func TestKeystoreRejectsAddressMismatch(t *testing.T) {
	dir := t.TempDir()
	ks, _ := NewKeystore(dir)
	if _, err := ks.Import("w", anvil0Hex); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "w.json")
	var m map[string]any
	data, _ := os.ReadFile(path)
	_ = json.Unmarshal(data, &m)
	m["address"] = "70997970c51812dc3a010c7d01b50e0d17dc79c8"
	data, _ = json.Marshal(m)
	_ = os.WriteFile(path, data, 0600)
	if _, err := ks.Get("w"); err == nil || !strings.Contains(err.Error(), "address") {
		t.Errorf("Get err = %v, want address mismatch", err)
	}
}

// writeLegacy writes a wallet file in the pre-v3 format (AES-GCM with the dev key).
func writeLegacy(t *testing.T, dir, name, privHex string) {
	t.Helper()
	enc, err := encrypt(mustDecodeHex(privHex))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{
		"name":          name,
		"address":       strings.ToLower(anvil0Addr),
		"encrypted_key": enc,
		"created_at":    "2025-01-02T03:04:05Z",
	})
	if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestKeystoreMigratesLegacyFile(t *testing.T) {
	dir := t.TempDir()
	writeLegacy(t, dir, "old", anvil0Hex)
	ks, _ := NewKeystore(dir)

	keys, err := ks.List()
	if err != nil || len(keys) != 1 || keys[0].Address != anvil0Addr {
		t.Fatalf("List legacy = %+v, %v", keys, err)
	}

	key, err := ks.Get("old")
	if err != nil {
		t.Fatalf("Get legacy: %v", err)
	}
	if bytesHex(key.PrivateKey) != anvil0Hex || key.Address != anvil0Addr {
		t.Errorf("legacy key = %s", key.Address)
	}
	want, _ := time.Parse(time.RFC3339, "2025-01-02T03:04:05Z")
	if !key.CreatedAt.Equal(want) {
		t.Errorf("CreatedAt = %v, want %v", key.CreatedAt, want)
	}

	// File is now v3, keeps metadata, and decrypts with the password.
	data, _ := os.ReadFile(filepath.Join(dir, "old.json"))
	var f walletFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.Version != 3 || f.Crypto == nil || f.EncryptedKey != "" || f.CreatedAt != "2025-01-02T03:04:05Z" || f.Name != "old" {
		t.Errorf("migrated file = %s", data)
	}
	info, _ := os.Stat(filepath.Join(dir, "old.json"))
	if info.Mode().Perm() != 0600 {
		t.Errorf("migrated mode = %v", info.Mode().Perm())
	}
	again, err := ks.Get("old")
	if err != nil || bytesHex(again.PrivateKey) != anvil0Hex {
		t.Errorf("Get after migration: %v", err)
	}
}

func TestKeystoreLegacyWithoutPasswordStaysLegacy(t *testing.T) {
	dir := t.TempDir()
	writeLegacy(t, dir, "old", anvil0Hex)
	before, _ := os.ReadFile(filepath.Join(dir, "old.json"))
	ks, _ := NewKeystore(dir)
	withPassword(t, func(string, bool) (string, error) { return "", errors.New("no tty") })

	key, err := ks.Get("old")
	if err != nil {
		t.Fatalf("Get legacy without password: %v", err)
	}
	if bytesHex(key.PrivateKey) != anvil0Hex {
		t.Error("wrong key")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "old.json"))
	if !bytes.Equal(before, after) {
		t.Error("legacy file changed without a password")
	}
}

func TestKeystoreNameValidation(t *testing.T) {
	tests := []struct {
		name  string
		valid bool
	}{
		{"alice", true},
		{"Wallet_1.2-x", true},
		{"0", true},
		{strings.Repeat("a", 64), true},
		{strings.Repeat("a", 65), false},
		{"", false},
		{"../x", false},
		{"a/b", false},
		{".hidden", false},
		{"-dash", false},
		{"sp ace", false},
		{"..", false},
		{"ünï", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ks, _ := NewKeystore(filepath.Join(dir, "wallets"))
			ops := map[string]func() error{
				"Create": func() error { _, err := ks.Create(tc.name); return err },
				"Import": func() error { _, err := ks.Import(tc.name, anvil0Hex); return err },
				"ImportMnemonic": func() error {
					_, err := ks.ImportMnemonic(tc.name, anvilMnemonic, 0)
					return err
				},
				"Get":    func() error { _, err := ks.Get(tc.name); return err },
				"Use":    func() error { return ks.Use(tc.name) },
				"Delete": func() error { return ks.Delete(tc.name) },
			}
			for op, f := range ops {
				err := f()
				if tc.valid {
					if errors.Is(err, ErrInvalidName) {
						t.Errorf("%s(%q) rejected a valid name", op, tc.name)
					}
					continue
				}
				if !errors.Is(err, ErrInvalidName) {
					t.Errorf("%s(%q) err = %v, want ErrInvalidName", op, tc.name, err)
				}
			}
			if !tc.valid {
				entries, _ := os.ReadDir(dir)
				if len(entries) != 1 {
					t.Errorf("files escaped the keystore dir: %v", entries)
				}
			}
		})
	}
}

func TestKeystoreActiveRejectsTamperedActiveFile(t *testing.T) {
	dir := t.TempDir()
	ks, _ := NewKeystore(dir)
	_ = os.WriteFile(filepath.Join(dir, ".active"), []byte("../evil"), 0600)
	if _, err := ks.Active(); !errors.Is(err, ErrInvalidName) {
		t.Errorf("Active err = %v, want ErrInvalidName", err)
	}
	if _, err := ks.ActiveAddress(); !errors.Is(err, ErrInvalidName) {
		t.Errorf("ActiveAddress err = %v, want ErrInvalidName", err)
	}
}

// TestCastInterop checks both directions against Foundry's cast, if installed.
func TestCastInterop(t *testing.T) {
	cast, err := exec.LookPath("cast")
	if err != nil {
		t.Skip("cast not on PATH")
	}
	orig := scryptN
	scryptN = standardScryptN // exercise the real default params
	t.Cleanup(func() { scryptN = orig })

	dir := t.TempDir()
	ks, _ := NewKeystore(dir)
	withPassword(t, func(string, bool) (string, error) { return "interop-pw", nil })
	if _, err := ks.Import("peth-made", anvil0Hex); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(cast, "wallet", "address", "--keystore", filepath.Join(dir, "peth-made.json"), "--password", "interop-pw").CombinedOutput()
	if err != nil {
		t.Fatalf("cast could not read peth file: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != anvil0Addr {
		t.Errorf("cast address = %s, want %s", got, anvil0Addr)
	}

	castDir := t.TempDir()
	out, err = exec.Command(cast, "wallet", "import", "made-by-cast", "--private-key", anvil0Hex, "--keystore-dir", castDir, "--unsafe-password", "interop-pw").CombinedOutput()
	if err != nil {
		t.Fatalf("cast wallet import: %v\n%s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(castDir, "made-by-cast"))
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "made-by-cast.json"), data, 0600)
	key, err := ks.Get("made-by-cast")
	if err != nil {
		t.Fatalf("peth could not read cast file: %v", err)
	}
	if key.Address != anvil0Addr {
		t.Errorf("address = %s", key.Address)
	}
}

func bytesHex(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&0x0f])
	}
	return string(out)
}
