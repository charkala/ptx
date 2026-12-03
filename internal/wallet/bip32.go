package wallet

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"

	secp256k1 "github.com/decred/dcrd/dcrec/secp256k1/v4"
)

const hardenedOffset = 0x80000000

var errInvalidChild = errors.New("invalid BIP-32 child key (try the next index)")

// extKey is a BIP-32 extended private key.
type extKey struct {
	key   secp256k1.ModNScalar
	chain [32]byte
}

// splitHMAC turns I = HMAC-SHA512 output into (IL as scalar, IR as chain code).
// It fails if IL >= n, as BIP-32 requires.
func splitHMAC(i []byte) (secp256k1.ModNScalar, [32]byte, error) {
	var il secp256k1.ModNScalar
	var cc [32]byte
	if overflow := il.SetByteSlice(i[:32]); overflow {
		return il, cc, errInvalidChild
	}
	copy(cc[:], i[32:])
	return il, cc, nil
}

func masterKey(seed []byte) (*extKey, error) {
	mac := hmac.New(sha512.New, []byte("Bitcoin seed"))
	mac.Write(seed)
	k, cc, err := splitHMAC(mac.Sum(nil))
	if err != nil || k.IsZero() {
		return nil, fmt.Errorf("invalid master key from seed")
	}
	return &extKey{key: k, chain: cc}, nil
}

// child derives CKDpriv(parent, index). Hardened indices use the private key,
// non-hardened ones use the compressed parent public key.
func (p *extKey) child(index uint32) (*extKey, error) {
	data := make([]byte, 0, 37)
	if index >= hardenedOffset {
		kb := p.key.Bytes()
		data = append(data, 0x00)
		data = append(data, kb[:]...)
	} else {
		priv := secp256k1.NewPrivateKey(&p.key)
		data = append(data, priv.PubKey().SerializeCompressed()...)
	}
	data = binary.BigEndian.AppendUint32(data, index)

	mac := hmac.New(sha512.New, p.chain[:])
	mac.Write(data)
	il, cc, err := splitHMAC(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	il.Add(&p.key)
	if il.IsZero() {
		return nil, errInvalidChild
	}
	return &extKey{key: il, chain: cc}, nil
}

// deriveEthKeyFromMnemonic validates the mnemonic and returns the private key at
// m/44'/60'/0'/0/index (empty BIP-39 passphrase), matching MetaMask, Foundry and Hardhat.
func deriveEthKeyFromMnemonic(phrase string, index uint32) ([]byte, error) {
	if err := validateMnemonic(phrase); err != nil {
		return nil, err
	}
	if index >= hardenedOffset {
		return nil, fmt.Errorf("account index %d out of range", index)
	}
	seed, err := mnemonicToSeed(phrase, "")
	if err != nil {
		return nil, err
	}
	k, err := masterKey(seed)
	if err != nil {
		return nil, err
	}
	path := []uint32{44 + hardenedOffset, 60 + hardenedOffset, 0 + hardenedOffset, 0, index}
	for _, i := range path {
		if k, err = k.child(i); err != nil {
			return nil, fmt.Errorf("derive m/44'/60'/0'/0/%d: %w", index, err)
		}
	}
	b := k.key.Bytes()
	return b[:], nil
}
