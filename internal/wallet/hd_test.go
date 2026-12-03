package wallet

import (
	"encoding/hex"
	"strings"
	"testing"
)

const (
	anvilMnemonic   = "test test test test test test test test test test test junk"
	abandonMnemonic = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
)

func TestWordlistLoaded(t *testing.T) {
	if len(bip39Words) != 2048 {
		t.Fatalf("wordlist has %d words, want 2048", len(bip39Words))
	}
	if bip39Words[0] != "abandon" || bip39Words[2047] != "zoo" {
		t.Errorf("wordlist ends = %q..%q", bip39Words[0], bip39Words[2047])
	}
}

func TestMnemonicToSeed(t *testing.T) {
	// Official BIP-39 test vectors (trezor/python-mnemonic vectors.json), passphrase "TREZOR".
	tests := []struct {
		name       string
		mnemonic   string
		passphrase string
		seed       string
	}{
		{
			name:       "trezor_12_words",
			mnemonic:   abandonMnemonic,
			passphrase: "TREZOR",
			seed:       "c55257c360c07c72029aebc1b53c05ed0362ada38ead3e3e9efa3708e53495531f09a6987599d18264c1e1c92f2cf141630c7a3c4ab7c81b2f001698e7463b04",
		},
		{
			name:       "trezor_24_words",
			mnemonic:   strings.Repeat("abandon ", 23) + "art",
			passphrase: "TREZOR",
			seed:       "bda85446c68413707090a52022edd26a1c9462295029f2e60cd7c4f2bbd3097170af7a4d73245cafa9c3cca8d561a7c3de6f5d4a10be8ed2a5e608d68f92fcc8",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			seed, err := mnemonicToSeed(tc.mnemonic, tc.passphrase)
			if err != nil {
				t.Fatalf("mnemonicToSeed: %v", err)
			}
			if got := hex.EncodeToString(seed); got != tc.seed {
				t.Errorf("seed = %s, want %s", got, tc.seed)
			}
		})
	}
}

func TestValidateMnemonic(t *testing.T) {
	tests := []struct {
		name     string
		mnemonic string
		wantErr  string // empty means valid
	}{
		{"valid_12", abandonMnemonic, ""},
		{"valid_anvil", anvilMnemonic, ""},
		{"valid_15", strings.Repeat("abandon ", 14) + "address", ""},
		{"valid_18", strings.Repeat("abandon ", 17) + "agent", ""},
		{"valid_21", strings.Repeat("abandon ", 20) + "admit", ""},
		{"valid_24", strings.Repeat("abandon ", 23) + "art", ""},
		{"bad_checksum", strings.Repeat("abandon ", 11) + "abandon", "checksum"},
		{"typo_word", "test test test test test test test test test test test junkk", "not in the BIP-39"},
		{"wrong_count_11", strings.Repeat("abandon ", 10) + "about", "12, 15, 18, 21 or 24"},
		{"wrong_count_13", strings.Repeat("abandon ", 12) + "about", "12, 15, 18, 21 or 24"},
		{"non_ascii", "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon ábout", "non-ASCII"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateMnemonic(tc.mnemonic)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validateMnemonic: unexpected error %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validateMnemonic err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestDeriveEthKeyFromMnemonic(t *testing.T) {
	// Expected addresses cross-checked with `cast wallet address --mnemonic ... --mnemonic-index N`.
	tests := []struct {
		name     string
		mnemonic string
		index    uint32
		addr     string
		privHex  string
	}{
		{"anvil_0", anvilMnemonic, 0, "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266", "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"},
		{"anvil_1", anvilMnemonic, 1, "0x70997970C51812dc3A010C7d01b50e0d17dc79C8", "59c6995e998f97a5a0044966f0945389dc9e86dae88c7a8412f4603b6b78690d"},
		{"abandon_0", abandonMnemonic, 0, "0x9858EfFD232B4033E47d90003D41EC34EcaEda94", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			priv, err := deriveEthKeyFromMnemonic(tc.mnemonic, tc.index)
			if err != nil {
				t.Fatalf("deriveEthKeyFromMnemonic: %v", err)
			}
			if tc.privHex != "" && hex.EncodeToString(priv) != tc.privHex {
				t.Errorf("priv = %x, want %s", priv, tc.privHex)
			}
			addr, err := deriveAddress(priv)
			if err != nil {
				t.Fatalf("deriveAddress: %v", err)
			}
			if addr != tc.addr {
				t.Errorf("address = %s, want %s", addr, tc.addr)
			}
		})
	}
}

func TestChecksumAddress(t *testing.T) {
	// Test vectors from EIP-55.
	tests := []string{
		"0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed",
		"0xfB6916095ca1df60bB79Ce92cE3Ea74c37c5d359",
		"0xdbF03B407c01E7cD3CBea99509d93f8DDDC8C6FB",
		"0xD1220A0cf47c7B9Be7A2E6BA89F429762e7b9aDb",
		"0x52908400098527886E0F7030069857D2E4169EE7",
		"0xde709f2102306220921060314715629080e2fb77",
	}
	for _, want := range tests {
		t.Run(want, func(t *testing.T) {
			for _, in := range []string{strings.ToLower(want), strings.ToLower(want[2:]), "0x" + strings.ToUpper(want[2:])} {
				got, err := checksumAddress(in)
				if err != nil {
					t.Fatalf("checksumAddress(%q): %v", in, err)
				}
				if got != want {
					t.Errorf("checksumAddress(%q) = %s, want %s", in, got, want)
				}
			}
		})
	}
	if _, err := checksumAddress("0x1234"); err == nil {
		t.Error("checksumAddress should reject short input")
	}
}
