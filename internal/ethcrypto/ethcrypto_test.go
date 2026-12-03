package ethcrypto

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

const anvilKey0 = "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.TrimPrefix(s, "0x"))
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

func TestKeccak256(t *testing.T) {
	tests := []struct {
		name  string
		input [][]byte
		want  string
	}{
		// Vectors from `cast keccak`.
		{"empty", nil, "c5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470"},
		{"hello", [][]byte{[]byte("hello")}, "1c8aff950685c2ed4bc3174f3472287b56d9517b9c948127319a09a7a36deac8"},
		{"hello split", [][]byte{[]byte("he"), []byte("llo")}, "1c8aff950685c2ed4bc3174f3472287b56d9517b9c948127319a09a7a36deac8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hex.EncodeToString(Keccak256(tt.input...))
			if got != tt.want {
				t.Errorf("Keccak256 = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestPrivToAddress(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		// Vectors from `cast wallet address --private-key <key>`.
		{"anvil #0", anvilKey0, "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"},
		{"key=1", "0000000000000000000000000000000000000000000000000000000000000001", "0x7E5F4552091A69125d5DfCb7b8C2659029395Bdf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr, err := PrivToAddress(mustHex(t, tt.key))
			if err != nil {
				t.Fatalf("PrivToAddress error: %v", err)
			}
			if len(addr) != 20 {
				t.Fatalf("address length = %d, want 20", len(addr))
			}
			if got := ChecksumAddress(addr); got != tt.want {
				t.Errorf("address = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestPrivToAddressInvalid(t *testing.T) {
	tests := []struct {
		name string
		key  []byte
	}{
		{"short", make([]byte, 31)},
		{"zero", make([]byte, 32)},
		{"nil", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := PrivToAddress(tt.key); err == nil {
				t.Error("expected error")
			}
		})
	}
}

func TestPubkeyToAddress(t *testing.T) {
	// Uncompressed pubkey of the secp256k1 generator G (private key = 1).
	pub := mustHex(t, "0479be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798483ada7726a3c4655da4fbfc0e1108a8fd17b448a68554199c47d08ffb10d4b8")
	tests := []struct {
		name string
		pub  []byte
	}{
		{"uncompressed 65", pub},
		{"raw 64", pub[1:]},
		{"compressed 33", mustHex(t, "0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr, err := PubkeyToAddress(tt.pub)
			if err != nil {
				t.Fatalf("PubkeyToAddress error: %v", err)
			}
			if got := ChecksumAddress(addr); got != "0x7E5F4552091A69125d5DfCb7b8C2659029395Bdf" {
				t.Errorf("address = %s", got)
			}
		})
	}
	if _, err := PubkeyToAddress([]byte{1, 2, 3}); err == nil {
		t.Error("expected error for bad pubkey")
	}
}

func TestChecksumAddress(t *testing.T) {
	// Examples from the EIP-55 specification.
	tests := []string{
		"0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed",
		"0xfB6916095ca1df60bB79Ce92cE3Ea74c37c5d359",
		"0xdbF03B407c01E7cD3CBea99509d93f8DDDC8C6FB",
		"0xD1220A0cf47c7B9Be7A2E6BA89F429762e7b9aDb",
		"0x52908400098527886E0F7030069857D2E4169EE7",
		"0x8617E340B3D01FA5F11F306F4090FD50E238070D",
		"0xde709f2102306220921060314715629080e2fb77",
		"0x27b1fdb04752bbc536007a920d24acb045561c26",
	}
	for _, want := range tests {
		t.Run(want, func(t *testing.T) {
			raw := mustHex(t, strings.ToLower(want))
			if got := ChecksumAddress(raw); got != want {
				t.Errorf("ChecksumAddress = %s, want %s", got, want)
			}
		})
	}
}

func TestSign(t *testing.T) {
	// Vector from `cast wallet sign --no-hash --private-key 0xac09... <keccak("hello")>`.
	hash := mustHex(t, "1c8aff950685c2ed4bc3174f3472287b56d9517b9c948127319a09a7a36deac8")
	wantCast := mustHex(t, "73eebf81a611136662d65778960c853fdcaf6eca86793ed9cabc30f2195937af78a07e601627da5b4cc80c0ab35f6894da19b4a01759d90c101d9c9dd1c6745d1b")

	sig, err := Sign(hash, mustHex(t, anvilKey0))
	if err != nil {
		t.Fatalf("Sign error: %v", err)
	}
	if len(sig) != 65 {
		t.Fatalf("sig length = %d, want 65", len(sig))
	}
	if !bytes.Equal(sig[:64], wantCast[:64]) {
		t.Errorf("r||s = %x, want %x", sig[:64], wantCast[:64])
	}
	// cast emits v = 27 + recid; Sign returns the bare recovery id.
	if sig[64] != wantCast[64]-27 {
		t.Errorf("v = %d, want %d", sig[64], wantCast[64]-27)
	}
}

func TestSignInvalid(t *testing.T) {
	key := make([]byte, 32)
	key[31] = 1
	tests := []struct {
		name string
		hash []byte
		key  []byte
	}{
		{"short hash", make([]byte, 31), key},
		{"zero key", make([]byte, 32), make([]byte, 32)},
		{"short key", make([]byte, 32), key[:31]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Sign(tt.hash, tt.key); err == nil {
				t.Error("expected error")
			}
		})
	}
}
