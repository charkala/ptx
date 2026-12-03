package wallet

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"

	"golang.org/x/crypto/scrypt"
	"golang.org/x/crypto/sha3"
)

// Scrypt parameters for new keystore files. These match geth's
// StandardScryptN/StandardScryptP and are stronger than Foundry's default (n=8192).
const (
	standardScryptN = 1 << 18
	standardScryptR = 8
	standardScryptP = 1
)

// scryptN is a variable so tests can use lighter parameters.
var scryptN = standardScryptN

// ErrWrongPassword is returned when the keystore MAC does not match, which
// almost always means the password is wrong.
var ErrWrongPassword = errors.New("could not decrypt key: wrong password")

// v3Crypto is the "crypto" object of a Web3 Secret Storage v3 file.
type v3Crypto struct {
	Cipher       string `json:"cipher"`
	CipherText   string `json:"ciphertext"`
	CipherParams struct {
		IV string `json:"iv"`
	} `json:"cipherparams"`
	KDF       string      `json:"kdf"`
	KDFParams v3KDFParams `json:"kdfparams"`
	MAC       string      `json:"mac"`
}

// v3KDFParams holds scrypt parameters. pbkdf2 files are rejected as unsupported.
type v3KDFParams struct {
	DKLen int    `json:"dklen"`
	N     int    `json:"n"`
	R     int    `json:"r"`
	P     int    `json:"p"`
	Salt  string `json:"salt"`
}

// encryptV3 encrypts a 32-byte private key with scrypt + AES-128-CTR and a
// keccak256 MAC, as geth and Foundry do.
func encryptV3(priv []byte, password string, n, r, p int) (*v3Crypto, error) {
	salt := make([]byte, 32)
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	dk, err := scrypt.Key([]byte(password), salt, n, r, p, 32)
	if err != nil {
		return nil, fmt.Errorf("scrypt: %w", err)
	}
	ct, err := aesCTR(dk[:16], iv, priv)
	if err != nil {
		return nil, err
	}
	c := &v3Crypto{
		Cipher:     "aes-128-ctr",
		CipherText: hex.EncodeToString(ct),
		KDF:        "scrypt",
		KDFParams:  v3KDFParams{DKLen: 32, N: n, R: r, P: p, Salt: hex.EncodeToString(salt)},
		MAC:        hex.EncodeToString(v3MAC(dk, ct)),
	}
	c.CipherParams.IV = hex.EncodeToString(iv)
	return c, nil
}

// decryptV3 derives the key with the file's own KDF params, checks the MAC and
// returns the plaintext private key.
func decryptV3(c *v3Crypto, password string) ([]byte, error) {
	if c == nil {
		return nil, errors.New("keystore has no crypto section")
	}
	if c.Cipher != "aes-128-ctr" {
		return nil, fmt.Errorf("unsupported cipher %q", c.Cipher)
	}
	kp := c.KDFParams
	if kp.DKLen < 32 {
		return nil, fmt.Errorf("kdf dklen %d too short", kp.DKLen)
	}
	salt, err := hex.DecodeString(kp.Salt)
	if err != nil {
		return nil, fmt.Errorf("decode salt: %w", err)
	}
	iv, err := hex.DecodeString(c.CipherParams.IV)
	if err != nil || len(iv) != aes.BlockSize {
		return nil, fmt.Errorf("invalid iv")
	}
	ct, err := hex.DecodeString(c.CipherText)
	if err != nil {
		return nil, fmt.Errorf("decode ciphertext: %w", err)
	}
	mac, err := hex.DecodeString(c.MAC)
	if err != nil {
		return nil, fmt.Errorf("decode mac: %w", err)
	}

	if c.KDF != "scrypt" {
		return nil, fmt.Errorf("unsupported kdf %q (only scrypt is supported)", c.KDF)
	}
	dk, err := scrypt.Key([]byte(password), salt, kp.N, kp.R, kp.P, kp.DKLen)
	if err != nil {
		return nil, fmt.Errorf("scrypt: %w", err)
	}

	if subtle.ConstantTimeCompare(v3MAC(dk, ct), mac) != 1 {
		return nil, ErrWrongPassword
	}
	return aesCTR(dk[:16], iv, ct)
}

// v3MAC is keccak256(derivedKey[16:32] || ciphertext).
func v3MAC(dk, ct []byte) []byte {
	h := sha3.NewLegacyKeccak256()
	h.Write(dk[16:32])
	h.Write(ct)
	return h.Sum(nil)
}

func aesCTR(key, iv, in []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(in))
	cipher.NewCTR(block, iv).XORKeyStream(out, in)
	return out, nil
}

// newUUID returns a random RFC 4122 version 4 UUID string.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
