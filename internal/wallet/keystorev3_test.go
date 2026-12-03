package wallet

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestV3RoundTrip(t *testing.T) {
	priv := mustDecodeHex("ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80")
	tests := []struct {
		name     string
		password string
	}{
		{"normal", "correct horse"},
		{"empty_password", ""},
		{"unicode_password", "pässwörd"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := encryptV3(priv, tc.password, 1<<10, 8, 1)
			if err != nil {
				t.Fatalf("encryptV3: %v", err)
			}
			if c.Cipher != "aes-128-ctr" || c.KDF != "scrypt" || c.KDFParams.N != 1<<10 || c.KDFParams.DKLen != 32 {
				t.Errorf("unexpected crypto params: %+v", c)
			}
			got, err := decryptV3(c, tc.password)
			if err != nil {
				t.Fatalf("decryptV3: %v", err)
			}
			if hex.EncodeToString(got) != hex.EncodeToString(priv) {
				t.Errorf("round trip mismatch")
			}
			if _, err := decryptV3(c, tc.password+"x"); !errors.Is(err, ErrWrongPassword) {
				t.Errorf("wrong password err = %v, want ErrWrongPassword", err)
			}
		})
	}
}

func TestV3DecryptFixtures(t *testing.T) {
	tests := []struct {
		name     string
		file     string
		password string
		privHex  string
	}{
		// Written by `cast wallet import cast-anvil0 --private-key <anvil #0> --unsafe-password peth-test` (scrypt n=8192).
		{"foundry_cast", "cast-anvil0.json", "peth-test", "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"},
		// Web3 Secret Storage spec test vector (scrypt n=262144 r=1 p=8; cast rejects r=1, geth accepts it).
		{"spec_scrypt", "spec-scrypt.json", "testpassword", "7a28b5ba57c53603b0b07b56bba752f7784bf506fa95edc395f5cf6c7514fe9d"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			var f walletFile
			if err := json.Unmarshal(data, &f); err != nil {
				t.Fatal(err)
			}
			got, err := decryptV3(f.Crypto, tc.password)
			if err != nil {
				t.Fatalf("decryptV3: %v", err)
			}
			if hex.EncodeToString(got) != tc.privHex {
				t.Errorf("priv = %x, want %s", got, tc.privHex)
			}
		})
	}
}

func TestV3DecryptRejectsUnsupported(t *testing.T) {
	priv := mustDecodeHex("ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80")
	tests := []struct {
		name   string
		mutate func(c *v3Crypto)
	}{
		{"cipher", func(c *v3Crypto) { c.Cipher = "aes-256-gcm" }},
		{"kdf", func(c *v3Crypto) { c.KDF = "argon2" }},
		{"pbkdf2", func(c *v3Crypto) { c.KDF = "pbkdf2" }},
		{"short_dklen", func(c *v3Crypto) { c.KDFParams.DKLen = 16 }},
		{"bad_iv", func(c *v3Crypto) { c.CipherParams.IV = "00" }},
		{"bad_n", func(c *v3Crypto) { c.KDFParams.N = 1000 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := encryptV3(priv, "pw", 1<<10, 8, 1)
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(c)
			if _, err := decryptV3(c, "pw"); err == nil {
				t.Error("decryptV3 should fail")
			}
		})
	}
	if _, err := decryptV3(nil, "pw"); err == nil {
		t.Error("decryptV3(nil) should fail")
	}
}

func TestNewUUID(t *testing.T) {
	a, b := newUUID(), newUUID()
	if a == b || len(a) != 36 || a[14] != '4' {
		t.Errorf("bad uuids %q %q", a, b)
	}
}
