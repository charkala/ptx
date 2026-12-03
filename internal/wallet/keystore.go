// Package wallet provides encrypted wallet key management for peth.
//
// Wallets are stored as Web3 Secret Storage v3 JSON files (scrypt +
// AES-128-CTR + keccak256 MAC), readable by geth and Foundry's cast, at
// <dir>/<name>.json with mode 0600. The password comes from PasswordFunc.
package wallet

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	secp256k1 "github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"golang.org/x/crypto/sha3"
)

// Sentinel errors for wallet operations.
var (
	ErrWalletNotFound = errors.New("wallet not found")
	ErrWalletExists   = errors.New("wallet already exists")
	ErrInvalidName    = errors.New("invalid wallet name: use 1-64 letters, digits, '.', '_' or '-', starting with a letter or digit")
)

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Key represents a wallet key with its metadata.
type Key struct {
	Name       string    `json:"name"`
	Address    string    `json:"address"`
	PrivateKey []byte    `json:"-"` // raw bytes, never serialized to JSON
	CreatedAt  time.Time `json:"created_at"`
}

// walletFile is the on-disk JSON. The standard v3 fields come first; name and
// created_at are peth metadata that geth and cast ignore. EncryptedKey is only
// present in legacy (pre-v3) files.
type walletFile struct {
	Address      string    `json:"address,omitempty"`
	Crypto       *v3Crypto `json:"crypto,omitempty"`
	ID           string    `json:"id,omitempty"`
	Version      int       `json:"version,omitempty"`
	Name         string    `json:"name,omitempty"`
	CreatedAt    string    `json:"created_at,omitempty"`
	EncryptedKey string    `json:"encrypted_key,omitempty"`
}

func (f *walletFile) isLegacy() bool { return f.Crypto == nil && f.EncryptedKey != "" }

// Keystore manages encrypted wallet storage in a directory.
type Keystore struct {
	dir string
}

// NewKeystore creates a new Keystore backed by the given directory.
func NewKeystore(dir string) (*Keystore, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create keystore dir: %w", err)
	}
	return &Keystore{dir: dir}, nil
}

// Create generates a new secp256k1 private key and saves it encrypted with
// the password from PasswordFunc.
func (ks *Keystore) Create(name string) (*Key, error) {
	if err := ks.checkNew(name); err != nil {
		return nil, err
	}
	privKey, err := secp256k1.GeneratePrivateKey()
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	return ks.saveKey(name, privKey.Serialize())
}

// Import imports a wallet from a hex private key or a BIP-39 mnemonic phrase.
// Mnemonics derive account index 0 (m/44'/60'/0'/0/0); use ImportMnemonic for others.
func (ks *Keystore) Import(name string, input string) (*Key, error) {
	if err := ks.checkNew(name); err != nil {
		return nil, err
	}

	input = strings.TrimSpace(input)

	if isHexKey(input) {
		return ks.importHex(name, input)
	}
	if isMnemonic(input) {
		return ks.ImportMnemonic(name, input, 0)
	}

	return nil, fmt.Errorf("unrecognized key format: must be hex private key or BIP39 mnemonic")
}

// ImportMnemonic imports the account at m/44'/60'/0'/0/index derived from a
// BIP-39 mnemonic (English wordlist, empty passphrase). The mnemonic's
// checksum is verified, so a typo returns an error instead of a wrong address.
func (ks *Keystore) ImportMnemonic(name, phrase string, index uint32) (*Key, error) {
	if err := ks.checkNew(name); err != nil {
		return nil, err
	}
	priv, err := deriveEthKeyFromMnemonic(phrase, index)
	if err != nil {
		return nil, err
	}
	return ks.saveKey(name, priv)
}

// List returns all wallets in the keystore without private keys. It reads
// only the plaintext address field, so it never asks for a password. A file
// without an address field (e.g. fresh from cast) is listed with an empty Address.
func (ks *Keystore) List() ([]*Key, error) {
	matches, err := filepath.Glob(filepath.Join(ks.dir, "*.json"))
	if err != nil {
		return nil, fmt.Errorf("list wallets: %w", err)
	}

	keys := make([]*Key, 0, len(matches))
	for _, path := range matches {
		name := strings.TrimSuffix(filepath.Base(path), ".json")
		if validateName(name) != nil {
			continue
		}
		f, err := readWalletFile(path)
		if err != nil {
			continue
		}
		addr, _ := checksumAddress(f.Address)
		t, _ := time.Parse(time.RFC3339, f.CreatedAt)
		keys = append(keys, &Key{Name: name, Address: addr, CreatedAt: t})
	}
	return keys, nil
}

// Get retrieves a wallet by name and decrypts its private key, asking
// PasswordFunc for the password. Legacy files are decrypted with the old
// built-in key and rewritten as v3 if a password is available.
func (ks *Keystore) Get(name string) (*Key, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}
	path := ks.path(name)
	f, err := readWalletFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrWalletNotFound
	}
	if err != nil {
		return nil, err
	}

	var priv []byte
	if f.isLegacy() {
		if priv, err = decrypt(f.EncryptedKey); err != nil {
			return nil, fmt.Errorf("decrypt legacy key: %w", err)
		}
	} else {
		pw, err := PasswordFunc(name, false)
		if err != nil {
			return nil, err
		}
		if priv, err = decryptV3(f.Crypto, pw); err != nil {
			return nil, fmt.Errorf("wallet %q: %w", name, err)
		}
	}
	if len(priv) != 32 {
		return nil, fmt.Errorf("wallet %q: private key is %d bytes, want 32", name, len(priv))
	}

	addr, err := deriveAddress(priv)
	if err != nil {
		return nil, err
	}
	if f.Address != "" && !strings.EqualFold(strings.TrimPrefix(f.Address, "0x"), addr[2:]) {
		return nil, fmt.Errorf("wallet %q: decrypted key is for %s but the file says address %s", name, addr, f.Address)
	}

	switch {
	case f.isLegacy():
		ks.migrateLegacy(name, f, priv) // best effort: key is usable either way
	case f.Address == "":
		f.Address = strings.ToLower(addr[2:]) // backfill so List works without a password
		if data, err := json.MarshalIndent(f, "", "  "); err == nil {
			_ = writeFileAtomic(path, data)
		}
	}

	t, _ := time.Parse(time.RFC3339, f.CreatedAt)
	return &Key{Name: name, Address: addr, PrivateKey: priv, CreatedAt: t}, nil
}

// Delete removes a wallet from the keystore.
func (ks *Keystore) Delete(name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	path := ks.path(name)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return ErrWalletNotFound
	}
	return os.Remove(path)
}

// Use sets the active wallet by writing the name to a .active file.
func (ks *Keystore) Use(name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	if !ks.exists(name) {
		return ErrWalletNotFound
	}
	activePath := filepath.Join(ks.dir, ".active")
	return os.WriteFile(activePath, []byte(name), 0600)
}

// Active returns the currently active wallet, decrypting its private key.
func (ks *Keystore) Active() (*Key, error) {
	name, err := ks.ActiveName()
	if err != nil {
		return nil, err
	}
	return ks.Get(name)
}

// ActiveAddress returns the active wallet's checksummed address without
// decrypting it. It falls back to Get only if the file has no address field.
func (ks *Keystore) ActiveAddress() (string, error) {
	name, err := ks.ActiveName()
	if err != nil {
		return "", err
	}
	f, err := readWalletFile(ks.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrWalletNotFound
	}
	if err != nil {
		return "", err
	}
	if addr, err := checksumAddress(f.Address); err == nil {
		return addr, nil
	}
	key, err := ks.Get(name)
	if err != nil {
		return "", err
	}
	return key.Address, nil
}

// PersonalSign implements eth_personal_sign.
// Hashes the message with the Ethereum prefix and signs with secp256k1.
// Returns a 0x-prefixed 65-byte signature: [r (32)] [s (32)] [v (1)].
// v is 27 or 28 per Ethereum convention.
func PersonalSign(privKeyBytes []byte, message string) (string, error) {
	hash := PersonalSignHash([]byte(message))
	sig, err := signHash(privKeyBytes, hash)
	if err != nil {
		return "", err
	}
	return "0x" + hex.EncodeToString(sig), nil
}

// PersonalSignHash computes the Ethereum personal_sign prefix hash:
// keccak256("\x19Ethereum Signed Message:\n" + len(message) + message)
func PersonalSignHash(message []byte) []byte {
	prefix := fmt.Sprintf("\x19Ethereum Signed Message:\n%d", len(message))
	h := sha3.NewLegacyKeccak256()
	h.Write([]byte(prefix))
	h.Write(message)
	return h.Sum(nil)
}

// signHash produces a recoverable secp256k1 ECDSA signature (65 bytes).
// Uses ecdsa.SignCompact which returns [recovery_flag (1)] [r (32)] [s (32)].
// We convert to Ethereum format: [r (32)] [s (32)] [v (1)] where v = 27 + recovery_flag.
func signHash(privKeyBytes []byte, hash []byte) ([]byte, error) {
	if len(hash) != 32 {
		return nil, fmt.Errorf("hash must be 32 bytes, got %d", len(hash))
	}

	privKey := secp256k1.PrivKeyFromBytes(privKeyBytes)

	// SignCompact returns: [flag (1 byte)] [r (32 bytes)] [s (32 bytes)]
	// flag = 27 + recovery_id (+ 4 if compressed pubkey)
	compact := ecdsa.SignCompact(privKey, hash, false) // false = uncompressed pubkey
	if len(compact) != 65 {
		return nil, fmt.Errorf("unexpected compact signature length: %d", len(compact))
	}

	// Convert decred compact format to Ethereum format
	// decred: [flag][r][s] where flag = 27 + recid (uncompressed)
	// ethereum: [r][s][v] where v = 27 + recid
	flag := compact[0]
	r := compact[1:33]
	s := compact[33:65]

	// v in Ethereum format: flag is already 27+recid for uncompressed
	v := flag

	out := make([]byte, 65)
	copy(out[0:32], r)
	copy(out[32:64], s)
	out[64] = v
	return out, nil
}

// --- internal helpers ---

func validateName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return nil
}

// checkNew validates the name and makes sure no wallet of that name exists.
func (ks *Keystore) checkNew(name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	if ks.exists(name) {
		return ErrWalletExists
	}
	return nil
}

// ActiveName returns the name of the active wallet without decrypting it.
func (ks *Keystore) ActiveName() (string, error) {
	data, err := os.ReadFile(filepath.Join(ks.dir, ".active"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("no active wallet set")
		}
		return "", err
	}
	name := strings.TrimSpace(string(data))
	if err := validateName(name); err != nil {
		return "", fmt.Errorf("active wallet file: %w", err)
	}
	return name, nil
}

func (ks *Keystore) exists(name string) bool {
	_, err := os.Stat(ks.path(name))
	return err == nil
}

func (ks *Keystore) path(name string) string {
	return filepath.Join(ks.dir, name+".json")
}

func readWalletFile(path string) (*walletFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f walletFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse wallet file: %w", err)
	}
	return &f, nil
}

// encodeV3 encrypts priv with the password from PasswordFunc and returns the
// file contents.
func encodeV3(name string, priv []byte, addr string, createdAt string) ([]byte, error) {
	pw, err := PasswordFunc(name, true)
	if err != nil {
		return nil, err
	}
	c, err := encryptV3(priv, pw, scryptN, standardScryptR, standardScryptP)
	if err != nil {
		return nil, fmt.Errorf("encrypt key: %w", err)
	}
	return json.MarshalIndent(walletFile{
		Address:   strings.ToLower(strings.TrimPrefix(addr, "0x")),
		Crypto:    c,
		ID:        newUUID(),
		Version:   3,
		Name:      name,
		CreatedAt: createdAt,
	}, "", "  ")
}

func (ks *Keystore) saveKey(name string, privBytes []byte) (*Key, error) {
	addr, err := deriveAddress(privBytes)
	if err != nil {
		return nil, fmt.Errorf("derive address: %w", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	data, err := encodeV3(name, privBytes, addr, now.Format(time.RFC3339))
	if err != nil {
		return nil, err
	}

	// O_EXCL so a concurrent create of the same name can't be overwritten.
	fh, err := os.OpenFile(ks.path(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil, ErrWalletExists
	}
	if err != nil {
		return nil, err
	}
	if _, err := fh.Write(data); err != nil {
		fh.Close()
		os.Remove(ks.path(name))
		return nil, err
	}
	if err := fh.Close(); err != nil {
		return nil, err
	}

	return &Key{
		Name:       name,
		Address:    addr,
		PrivateKey: privBytes,
		CreatedAt:  now,
	}, nil
}

// migrateLegacy rewrites a legacy file as v3. If no password can be obtained
// or the write fails, the legacy file is left untouched.
func (ks *Keystore) migrateLegacy(name string, f *walletFile, priv []byte) {
	addr, err := deriveAddress(priv)
	if err != nil {
		return
	}
	data, err := encodeV3(name, priv, addr, f.CreatedAt)
	if err != nil {
		return
	}
	_ = writeFileAtomic(ks.path(name), data)
}

// writeFileAtomic replaces path with data via a 0600 temp file and rename.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".peth-wallet-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (ks *Keystore) importHex(name string, input string) (*Key, error) {
	input = strings.TrimPrefix(input, "0x")
	privBytes, err := hex.DecodeString(input)
	if err != nil {
		return nil, fmt.Errorf("decode hex key: %w", err)
	}
	if len(privBytes) != 32 {
		return nil, fmt.Errorf("private key must be 32 bytes, got %d", len(privBytes))
	}
	return ks.saveKey(name, privBytes)
}

// deriveAddress computes the EIP-55 checksummed Ethereum address for
// secp256k1 private key bytes: keccak256(uncompressed_pubkey[1:])[12:].
func deriveAddress(privBytes []byte) (string, error) {
	privKey := secp256k1.PrivKeyFromBytes(privBytes)
	pubBytes := privKey.PubKey().SerializeUncompressed()

	h := sha3.NewLegacyKeccak256()
	h.Write(pubBytes[1:])
	hash := h.Sum(nil)

	return checksumAddress(hex.EncodeToString(hash[12:]))
}

// isHexKey returns true if the input looks like a hex-encoded private key.
func isHexKey(s string) bool {
	s = strings.TrimPrefix(s, "0x")
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// isMnemonic returns true if the input looks like a mnemonic attempt (more than
// one word). Word count and checksum are checked by validateMnemonic.
func isMnemonic(s string) bool {
	return len(strings.Fields(s)) > 1
}
