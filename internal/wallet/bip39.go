package wallet

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"fmt"
	"strings"
)

// bip39_english.txt is the official English BIP-39 wordlist from
// https://github.com/bitcoin/bips/blob/master/bip-0039/english.txt
// sha256: 2f5eed53a4727b4bf8880d8f3f199efc90e58503646d9ff8eff3a2ed3b24dbda
//
//go:embed bip39_english.txt
var bip39WordlistRaw string

var (
	bip39Words = strings.Fields(bip39WordlistRaw)
	bip39Index = func() map[string]int {
		m := make(map[string]int, len(bip39Words))
		for i, w := range bip39Words {
			m[w] = i
		}
		return m
	}()
)

// normalizeMnemonic lowercases the phrase and collapses whitespace to single
// spaces. Non-ASCII input is rejected because peth does not implement the NFKD
// normalization BIP-39 requires for it.
func normalizeMnemonic(phrase string) (string, error) {
	for i := 0; i < len(phrase); i++ {
		if phrase[i] >= 0x80 {
			return "", fmt.Errorf("mnemonic contains non-ASCII characters; only the English BIP-39 wordlist is supported")
		}
	}
	return strings.ToLower(strings.Join(strings.Fields(phrase), " ")), nil
}

// validateMnemonic checks word count, wordlist membership and the BIP-39 checksum.
func validateMnemonic(phrase string) error {
	phrase, err := normalizeMnemonic(phrase)
	if err != nil {
		return err
	}
	words := strings.Fields(phrase)
	switch len(words) {
	case 12, 15, 18, 21, 24:
	default:
		return fmt.Errorf("mnemonic has %d words; must have 12, 15, 18, 21 or 24", len(words))
	}

	// Pack the 11-bit word indices into a bit buffer: entropy followed by checksum.
	totalBits := len(words) * 11
	csBits := totalBits / 33
	entBits := totalBits - csBits
	buf := make([]byte, (totalBits+7)/8)
	for i, w := range words {
		idx, ok := bip39Index[w]
		if !ok {
			return fmt.Errorf("mnemonic word %d (%q) is not in the BIP-39 English wordlist", i+1, w)
		}
		for b := 0; b < 11; b++ {
			if idx&(1<<(10-b)) != 0 {
				pos := i*11 + b
				buf[pos/8] |= 1 << (7 - pos%8)
			}
		}
	}

	entropy := buf[:entBits/8]
	hash := sha256.Sum256(entropy)
	for b := 0; b < csBits; b++ {
		pos := entBits + b
		got := buf[pos/8]>>(7-pos%8)&1 == 1
		want := hash[0]>>(7-b)&1 == 1
		if got != want {
			return fmt.Errorf("mnemonic checksum mismatch; check the words for typos")
		}
	}
	return nil
}

// mnemonicToSeed returns the 64-byte BIP-39 seed:
// PBKDF2-HMAC-SHA512(mnemonic, "mnemonic"+passphrase, 2048 iterations).
// It does not validate the checksum; call validateMnemonic first.
func mnemonicToSeed(phrase, passphrase string) ([]byte, error) {
	phrase, err := normalizeMnemonic(phrase)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(passphrase); i++ {
		if passphrase[i] >= 0x80 {
			return nil, fmt.Errorf("mnemonic passphrase contains non-ASCII characters")
		}
	}
	return pbkdf2.Key(sha512.New, phrase, []byte("mnemonic"+passphrase), 2048, 64)
}
