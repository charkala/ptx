package tx

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"
)

func TestRLPEncode(t *testing.T) {
	lorem := "Lorem ipsum dolor sit amet, consectetur adipisicing elit"
	bigVal, _ := new(big.Int).SetString("102030405060708090a0b0c0d0e0f2", 16)

	tests := []struct {
		name string
		got  []byte
		want string
	}{
		// Vectors from the Ethereum RLP specification (ethereum.org/developers/docs/data-structures-and-encoding/rlp).
		{"string dog", rlpBytes([]byte("dog")), "83646f67"},
		{"list cat dog", rlpList(rlpBytes([]byte("cat")), rlpBytes([]byte("dog"))), "c88363617483646f67"},
		{"empty string", rlpBytes(nil), "80"},
		{"empty list", rlpList(), "c0"},
		{"uint 0", rlpUint(0), "80"},
		{"byte 0x00", rlpBytes([]byte{0x00}), "00"},
		{"byte 0x0f", rlpBytes([]byte{0x0f}), "0f"},
		{"byte 0x7f", rlpBytes([]byte{0x7f}), "7f"},
		{"byte 0x80", rlpBytes([]byte{0x80}), "8180"},
		{"uint 15", rlpUint(15), "0f"},
		{"uint 1024", rlpUint(1024), "820400"},
		{"set theoretic", rlpList(rlpList(), rlpList(rlpList()), rlpList(rlpList(), rlpList(rlpList()))), "c7c0c1c0c3c0c1c0"},
		{"long string", rlpBytes([]byte(lorem)), "b838" + hex.EncodeToString([]byte(lorem))},
		{"big int", rlpBig(bigVal), "8f102030405060708090a0b0c0d0e0f2"},
		{"big nil", rlpBig(nil), "80"},
		{"big zero", rlpBig(new(big.Int)), "80"},
		// Long list vector from `cast to-rlp '["0x<cat x17>","0x01"]'`.
		{"long list", rlpList(rlpBytes([]byte(strings.Repeat("cat ", 17))), rlpUint(1)),
			"f847b844" + hex.EncodeToString([]byte(strings.Repeat("cat ", 17))) + "01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hex.EncodeToString(tt.got); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestRLPLongHeaderLength(t *testing.T) {
	// 1024-byte string: 0xb9 0x04 0x00 prefix.
	enc := rlpBytes(make([]byte, 1024))
	if hex.EncodeToString(enc[:3]) != "b90400" || len(enc) != 1027 {
		t.Errorf("prefix = %x, len = %d", enc[:3], len(enc))
	}
}
