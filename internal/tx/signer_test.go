package tx

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/charkala/peth/internal/ethcrypto"
)

// Anvil / Hardhat default account #0.
const (
	testKeyHex  = "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"
	testFrom    = "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"
	testToAnvil = "0x70997970C51812dc3A010C7d01b09f9e17dc79C8"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	k, err := hex.DecodeString(testKeyHex)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// Raw-tx vectors generated offline with Foundry cast 1.8.4:
//
//	cast mktx --private-key 0xac09...ff80 [--legacy] --nonce N --gas-limit G \
//	  --gas-price P [--priority-gas-price T] --chain C --value V <to> [data]
//
// Hashes from `cast keccak <raw>`.
func TestLocalSignerVectors(t *testing.T) {
	tests := []struct {
		name     string
		tx       Transaction
		wantRaw  string
		wantHash string
	}{
		{
			name: "legacy eip155 transfer",
			tx: Transaction{
				From: testFrom, To: testToAnvil, Value: "100000000000000000",
				Nonce: 0, GasLimit: 21000, GasPrice: "20000000000", ChainID: 31337,
			},
			wantRaw:  "f86e808504a817c8008252089470997970c51812dc3a010c7d01b09f9e17dc79c888016345785d8a00008082f4f6a01c84876a687ba532ca64ce470f381aa831cfad43a4798de6a1d60a3e1a3c3fefa041ddf5a8bcea6c7f8a9e4814a3c091586e5cec60ea1027ab5ac444ff978e641d",
			wantHash: "0xa407a16ce926a781e0b9c2c6bd05717fdc83dcdc1ca7c486452b37ea22f3384f",
		},
		{
			name: "legacy with data mainnet",
			tx: Transaction{
				From: testFrom, To: testToAnvil, Value: "0", Data: []byte{0xde, 0xad, 0xbe, 0xef},
				Nonce: 7, GasLimit: 60000, GasPrice: "1000000000", ChainID: 1,
			},
			wantRaw: "f86707843b9aca0082ea609470997970c51812dc3a010c7d01b09f9e17dc79c88084deadbeef25a03b3df84898243dab65b0c8466c621e750f60923d27a9c16b50de2a65cea690b1a0376177cfcf2f36372f3dbfe6b624190af4cdfd06ffdcf6b2941a26b6701a341f",
		},
		{
			name: "eip1559 transfer",
			tx: Transaction{
				From: testFrom, To: testToAnvil, Value: "100000000000000000",
				Nonce: 0, GasLimit: 21000, MaxFeePerGas: "30000000000", MaxPriorityFeePerGas: "1000000000", ChainID: 31337,
			},
			wantRaw:  "02f875827a6980843b9aca008506fc23ac008252089470997970c51812dc3a010c7d01b09f9e17dc79c888016345785d8a000080c001a0786b7e63fa5d4437c2af9c0cd5c918bb3484f5b7a2593c71443863106a294470a012c5e7140755bd9f3ee6b7ddc581b50895868203cb45c0097a3a955686de4dcd",
			wantHash: "0xb1b23810ada24a4afb300085110bd7f267651fcea5bb6c384d204a7249c230ec",
		},
		{
			name: "eip1559 with data optimism",
			tx: Transaction{
				From: testFrom, To: testToAnvil, Data: []byte{0xa9, 0x05, 0x9c, 0xbb},
				Nonce: 3, GasLimit: 100000, MaxFeePerGas: "50000000000", MaxPriorityFeePerGas: "2000000000", ChainID: 10,
			},
			wantRaw: "02f8700a038477359400850ba43b7400830186a09470997970c51812dc3a010c7d01b09f9e17dc79c88084a9059cbbc001a03ef1cb6f3f751bf4b5ef2da8896c27050e5242e87c89f9573818b663d0dc069ea0330a7e8008f61ea0934906ee7fcef28b679a6cabdd1b9f4c3963ca4140d7815f",
		},
	}
	signer := NewLocalSigner()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := tt.tx
			signed, err := signer.Sign(&tx, testKey(t))
			if err != nil {
				t.Fatalf("Sign error: %v", err)
			}
			if got := hex.EncodeToString(signed.RawTx); got != tt.wantRaw {
				t.Errorf("RawTx =\n%s\nwant\n%s", got, tt.wantRaw)
			}
			wantHash := tt.wantHash
			if wantHash == "" {
				wantHash = "0x" + hex.EncodeToString(ethcrypto.Keccak256(signed.RawTx))
			}
			if signed.Hash != wantHash {
				t.Errorf("Hash = %s, want %s", signed.Hash, wantHash)
			}
			if signed.Nonce != tt.tx.Nonce || signed.To != tt.tx.To || signed.From != tt.tx.From {
				t.Errorf("metadata mismatch: %+v", signed)
			}
		})
	}
}

func TestLocalSignerFillsFrom(t *testing.T) {
	tx := &Transaction{To: testToAnvil, GasLimit: 21000, GasPrice: "1", ChainID: 1}
	signed, err := NewLocalSigner().Sign(tx, testKey(t))
	if err != nil {
		t.Fatalf("Sign error: %v", err)
	}
	if signed.From != testFrom {
		t.Errorf("From = %s, want %s", signed.From, testFrom)
	}
}

func TestLocalSignerErrors(t *testing.T) {
	base := Transaction{From: testFrom, To: testToAnvil, GasLimit: 21000, GasPrice: "1", ChainID: 1}
	tests := []struct {
		name    string
		mutate  func(tx *Transaction)
		key     []byte
		wantErr string
	}{
		{"from mismatch", func(tx *Transaction) { tx.From = "0x0000000000000000000000000000000000000001" }, nil, "does not match"},
		{"bad value", func(tx *Transaction) { tx.Value = "1.5" }, nil, "value"},
		{"negative value", func(tx *Transaction) { tx.Value = "-1" }, nil, "value"},
		{"bad gas price", func(tx *Transaction) { tx.GasPrice = "abc" }, nil, "gas price"},
		{"bad max fee", func(tx *Transaction) { tx.MaxFeePerGas = "x" }, nil, "max fee"},
		{"bad priority fee", func(tx *Transaction) { tx.MaxFeePerGas = "1"; tx.MaxPriorityFeePerGas = "x" }, nil, "priority fee"},
		{"bad to", func(tx *Transaction) { tx.To = "0x1234" }, nil, "to"},
		{"no chain id", func(tx *Transaction) { tx.ChainID = 0 }, nil, "chain ID"},
		{"bad key", func(tx *Transaction) {}, make([]byte, 32), "private key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := base
			tt.mutate(&tx)
			key := tt.key
			if key == nil {
				key = testKey(t)
			}
			_, err := NewLocalSigner().Sign(&tx, key)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLocalSignerContractCreation(t *testing.T) {
	// Empty To encodes as an empty RLP string (0x80) in the `to` slot.
	tx := &Transaction{Data: []byte{0x60, 0x00}, GasLimit: 60000, GasPrice: "1", ChainID: 1}
	signed, err := NewLocalSigner().Sign(tx, testKey(t))
	if err != nil {
		t.Fatalf("Sign error: %v", err)
	}
	// list header, nonce 0x80, gasPrice 0x01, gas 0x82ea60, to 0x80
	if got := hex.EncodeToString(signed.RawTx[2:8]); got != "800182ea6080" {
		t.Errorf("prefix = %s", got)
	}
}

func TestParseQuantity(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "0", false},
		{"0", "0", false},
		{"1000", "1000", false},
		{"0x10", "16", false},
		{"0X10", "16", false},
		{"-1", "", true},
		{"1.5", "", true},
		{"0x", "", true},
		{"abc", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseQuantity(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got.String() != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}
