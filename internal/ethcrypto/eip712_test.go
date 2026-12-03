package ethcrypto

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Signatures from `cast wallet sign --private-key 0xac09...ff80 --data --from-file testdata/<file>`
// (Foundry cast 1.8.4). The Mail digest is the canonical example from the EIP-712 spec.
func TestHashTypedDataVectors(t *testing.T) {
	tests := []struct {
		file       string
		wantDigest string
		wantSig    string
	}{
		{
			file:       "eip712_mail.json",
			wantDigest: "be609aee343fb3c4b28e1df9e632fca64fcfaede20f02e86244efddf30957bd2",
			wantSig:    "6ea8bb309a3401225701f3565e32519f94a0ea91a5910ce9229fe488e773584c0390416a2190d9560219dab757ecca2029e63fa9d1c2aebf676cc25b9f03126a1b",
		},
		{
			file:    "eip712_complex.json",
			wantSig: "e43c288bc9beca70c1f893bdb565118a5e2ff1820895a4f6749caa9081310c97770e60427cd0db985513ce51c965b951100d38c032a58b696a3a7121af7b54151b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			digest, err := HashTypedData(readFixture(t, tt.file))
			if err != nil {
				t.Fatalf("HashTypedData error: %v", err)
			}
			if tt.wantDigest != "" && hex.EncodeToString(digest) != tt.wantDigest {
				t.Errorf("digest = %x, want %s", digest, tt.wantDigest)
			}
			sig, err := Sign(digest, mustHex(t, anvilKey0))
			if err != nil {
				t.Fatal(err)
			}
			sig[64] += 27
			if got := hex.EncodeToString(sig); got != tt.wantSig {
				t.Errorf("signature = %s, want %s (cast)", got, tt.wantSig)
			}
		})
	}
}

func TestEncodeTypeMail(t *testing.T) {
	var td typedData
	if err := json.Unmarshal(readFixture(t, "eip712_mail.json"), &td); err != nil {
		t.Fatal(err)
	}
	got, err := encodeType(td.Types, "Mail")
	if err != nil {
		t.Fatal(err)
	}
	// From the EIP-712 specification.
	want := "Mail(Person from,Person to,string contents)Person(string name,address wallet)"
	if got != want {
		t.Errorf("encodeType = %q, want %q", got, want)
	}
}

func TestHashTypedDataInfersDomainType(t *testing.T) {
	// Without an EIP712Domain entry the type is built from the domain fields present.
	var doc map[string]interface{}
	json.Unmarshal(readFixture(t, "eip712_mail.json"), &doc)
	delete(doc["types"].(map[string]interface{}), "EIP712Domain")
	b, _ := json.Marshal(doc)
	digest, err := HashTypedData(b)
	if err != nil {
		t.Fatalf("HashTypedData error: %v", err)
	}
	if hex.EncodeToString(digest) != "be609aee343fb3c4b28e1df9e632fca64fcfaede20f02e86244efddf30957bd2" {
		t.Errorf("digest = %x", digest)
	}
}

func TestHashTypedDataRecursiveType(t *testing.T) {
	// A self-referencing type must not loop forever in encodeType.
	doc := `{"types":{"EIP712Domain":[],"Node":[{"name":"v","type":"uint8"},{"name":"kids","type":"Node[]"}]},
		"primaryType":"Node","domain":{},"message":{"v":1,"kids":[{"v":2,"kids":[]}]}}`
	if _, err := HashTypedData([]byte(doc)); err != nil {
		t.Fatalf("HashTypedData error: %v", err)
	}
}

func TestHashTypedDataErrors(t *testing.T) {
	wrap := func(fieldType, value string) string {
		return `{"types":{"EIP712Domain":[],"T":[{"name":"f","type":"` + fieldType + `"}]},"primaryType":"T","domain":{},"message":{"f":` + value + `}}`
	}
	tests := []struct {
		name    string
		doc     string
		wantErr string
	}{
		{"bad json", `{`, "parse"},
		{"no primary type", `{"types":{"EIP712Domain":[]},"domain":{},"message":{}}`, "primaryType"},
		{"unknown primary", `{"types":{"EIP712Domain":[]},"primaryType":"X","domain":{},"message":{}}`, "X"},
		{"unknown field type", wrap("Foo", `1`), "Foo"},
		{"missing field", `{"types":{"EIP712Domain":[],"T":[{"name":"f","type":"uint8"}]},"primaryType":"T","domain":{},"message":{}}`, "missing"},
		{"uint overflow", wrap("uint8", `256`), "out of range"},
		{"uint negative", wrap("uint256", `-1`), "out of range"},
		{"int underflow", wrap("int8", `-129`), "out of range"},
		{"int overflow", wrap("int8", `"128"`), "out of range"},
		{"bad number", wrap("uint256", `"abc"`), "integer"},
		{"bad bits", wrap("uint7", `1`), "uint7"},
		{"bad address", wrap("address", `"0x1234"`), "address"},
		{"bytes4 too long", wrap("bytes4", `"0x0102030405"`), "bytes4"},
		{"bad bytesN size", wrap("bytes33", `"0x01"`), "bytes33"},
		{"bad bytes hex", wrap("bytes", `"0xzz"`), "hex"},
		{"bool wrong type", wrap("bool", `"yes"`), "bool"},
		{"string wrong type", wrap("string", `5`), "string"},
		{"array wrong type", wrap("uint8[]", `5`), "array"},
		{"fixed array length", wrap("uint8[2]", `[1]`), "length"},
		{"struct wrong type", `{"types":{"EIP712Domain":[],"S":[{"name":"a","type":"uint8"}],"T":[{"name":"f","type":"S"}]},"primaryType":"T","domain":{},"message":{"f":5}}`, "object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := HashTypedData([]byte(tt.doc))
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestHashTypedDataPrimitiveForms(t *testing.T) {
	// Equivalent encodings of the same values must hash identically.
	doc := func(u, b, flag string) string {
		return `{"types":{"EIP712Domain":[],"T":[{"name":"u","type":"uint256"},{"name":"b","type":"bytes2"},{"name":"flag","type":"bool"}]},
			"primaryType":"T","domain":{},"message":{"u":` + u + `,"b":` + b + `,"flag":` + flag + `}}`
	}
	a, err := HashTypedData([]byte(doc(`255`, `"0x0102"`, `true`)))
	if err != nil {
		t.Fatal(err)
	}
	for _, alt := range [][3]string{
		{`"255"`, `"0x0102"`, `true`},
		{`"0xff"`, `"0x0102"`, `"true"`},
	} {
		b, err := HashTypedData([]byte(doc(alt[0], alt[1], alt[2])))
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(a) != hex.EncodeToString(b) {
			t.Errorf("%v hashed differently", alt)
		}
	}
}
