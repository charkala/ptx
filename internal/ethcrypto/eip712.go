package ethcrypto

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// typedField is one member of an EIP-712 struct type.
type typedField struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// typedData is the eth_signTypedData_v4 payload.
type typedData struct {
	Types       map[string][]typedField `json:"types"`
	PrimaryType string                  `json:"primaryType"`
	Domain      map[string]interface{}  `json:"domain"`
	Message     map[string]interface{}  `json:"message"`
}

// domainFieldOrder is used to build EIP712Domain when the payload omits it.
var domainFieldOrder = []typedField{
	{"name", "string"},
	{"version", "string"},
	{"chainId", "uint256"},
	{"verifyingContract", "address"},
	{"salt", "bytes32"},
}

var (
	two256  = new(big.Int).Lsh(big.NewInt(1), 256)
	big1    = big.NewInt(1)
	eip191B = []byte{0x19, 0x01}
)

// HashTypedData returns the EIP-712 digest that eth_signTypedData_v4 signs:
// keccak256(0x1901 || domainSeparator || hashStruct(primaryType, message)).
// Supports nested structs, dynamic and fixed arrays (including arrays of
// structs), string, bytes, bytesN, uintN, intN, address, and bool.
func HashTypedData(jsonBytes []byte) ([]byte, error) {
	var td typedData
	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	dec.UseNumber()
	if err := dec.Decode(&td); err != nil {
		return nil, fmt.Errorf("parse typed data: %w", err)
	}
	if td.PrimaryType == "" {
		return nil, fmt.Errorf("typed data: missing primaryType")
	}
	if td.Types == nil {
		td.Types = map[string][]typedField{}
	}
	if _, ok := td.Types["EIP712Domain"]; !ok {
		var fields []typedField
		for _, f := range domainFieldOrder {
			if _, present := td.Domain[f.Name]; present {
				fields = append(fields, f)
			}
		}
		td.Types["EIP712Domain"] = fields
	}

	domainSep, err := hashStruct(td.Types, "EIP712Domain", td.Domain)
	if err != nil {
		return nil, fmt.Errorf("domain: %w", err)
	}
	if td.PrimaryType == "EIP712Domain" {
		return Keccak256(eip191B, domainSep), nil
	}
	msgHash, err := hashStruct(td.Types, td.PrimaryType, td.Message)
	if err != nil {
		return nil, fmt.Errorf("message: %w", err)
	}
	return Keccak256(eip191B, domainSep, msgHash), nil
}

// hashStruct is keccak256(typeHash || encodeData(fields)).
func hashStruct(types map[string][]typedField, name string, data map[string]interface{}) ([]byte, error) {
	enc, err := encodeData(types, name, data)
	if err != nil {
		return nil, err
	}
	return Keccak256(enc), nil
}

func encodeData(types map[string][]typedField, name string, data map[string]interface{}) ([]byte, error) {
	typeStr, err := encodeType(types, name)
	if err != nil {
		return nil, err
	}
	fields := types[name]
	out := make([]byte, 0, 32*(1+len(fields)))
	out = append(out, Keccak256([]byte(typeStr))...)
	for _, f := range fields {
		v, ok := data[f.Name]
		if !ok || v == nil {
			return nil, fmt.Errorf("missing value for field %s of type %s", f.Name, f.Type)
		}
		enc, err := encodeValue(types, f.Type, v)
		if err != nil {
			return nil, fmt.Errorf("field %s: %w", f.Name, err)
		}
		out = append(out, enc...)
	}
	return out, nil
}

// encodeType renders "Primary(type name,...)Dep1(...)Dep2(...)" with
// referenced struct types sorted by name.
func encodeType(types map[string][]typedField, primary string) (string, error) {
	if _, ok := types[primary]; !ok {
		return "", fmt.Errorf("unknown struct type %q", primary)
	}
	seen := map[string]bool{}
	collectDeps(types, primary, seen)
	delete(seen, primary)
	deps := make([]string, 0, len(seen))
	for d := range seen {
		deps = append(deps, d)
	}
	sort.Strings(deps)

	var sb strings.Builder
	for _, name := range append([]string{primary}, deps...) {
		sb.WriteString(name)
		sb.WriteByte('(')
		for i, f := range types[name] {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(f.Type)
			sb.WriteByte(' ')
			sb.WriteString(f.Name)
		}
		sb.WriteByte(')')
	}
	return sb.String(), nil
}

func collectDeps(types map[string][]typedField, typ string, seen map[string]bool) {
	if i := strings.IndexByte(typ, '['); i >= 0 {
		typ = typ[:i]
	}
	if _, ok := types[typ]; !ok || seen[typ] {
		return
	}
	seen[typ] = true
	for _, f := range types[typ] {
		collectDeps(types, f.Type, seen)
	}
}

// encodeValue returns the 32-byte encoding of v as type typ.
func encodeValue(types map[string][]typedField, typ string, v interface{}) ([]byte, error) {
	if strings.HasSuffix(typ, "]") {
		open := strings.LastIndexByte(typ, '[')
		if open < 0 {
			return nil, fmt.Errorf("malformed array type %q", typ)
		}
		elemType, size := typ[:open], typ[open+1:len(typ)-1]
		arr, ok := v.([]interface{})
		if !ok {
			return nil, fmt.Errorf("expected array for %s", typ)
		}
		if size != "" {
			n, err := strconv.Atoi(size)
			if err != nil {
				return nil, fmt.Errorf("malformed array type %q", typ)
			}
			if len(arr) != n {
				return nil, fmt.Errorf("%s: array length %d, want %d", typ, len(arr), n)
			}
		}
		buf := make([]byte, 0, 32*len(arr))
		for i, el := range arr {
			enc, err := encodeValue(types, elemType, el)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			buf = append(buf, enc...)
		}
		return Keccak256(buf), nil
	}

	if _, ok := types[typ]; ok {
		m, ok := v.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("expected object for struct %s", typ)
		}
		return hashStruct(types, typ, m)
	}

	switch {
	case typ == "string":
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", v)
		}
		return Keccak256([]byte(s)), nil

	case typ == "bytes":
		b, err := hexValue(v)
		if err != nil {
			return nil, err
		}
		return Keccak256(b), nil

	case typ == "bool":
		var b bool
		switch x := v.(type) {
		case bool:
			b = x
		case string:
			if x != "true" && x != "false" {
				return nil, fmt.Errorf("invalid bool %q", x)
			}
			b = x == "true"
		default:
			return nil, fmt.Errorf("expected bool, got %T", v)
		}
		out := make([]byte, 32)
		if b {
			out[31] = 1
		}
		return out, nil

	case typ == "address":
		b, err := hexValue(v)
		if err != nil || len(b) != 20 {
			return nil, fmt.Errorf("invalid address %v", v)
		}
		return leftPad32(b), nil

	case strings.HasPrefix(typ, "bytes"):
		n, err := strconv.Atoi(typ[5:])
		if err != nil || n < 1 || n > 32 {
			return nil, fmt.Errorf("unknown type %q", typ)
		}
		b, err := hexValue(v)
		if err != nil {
			return nil, err
		}
		if len(b) > n {
			return nil, fmt.Errorf("%s: value has %d bytes", typ, len(b))
		}
		out := make([]byte, 32)
		copy(out, b)
		return out, nil

	case strings.HasPrefix(typ, "uint"), strings.HasPrefix(typ, "int"):
		signed := typ[0] == 'i'
		bits, err := strconv.Atoi(strings.TrimPrefix(strings.TrimPrefix(typ, "u"), "int"))
		if err != nil || bits < 8 || bits > 256 || bits%8 != 0 {
			return nil, fmt.Errorf("unknown type %q", typ)
		}
		n, err := intValue(v)
		if err != nil {
			return nil, err
		}
		var lo, hi *big.Int // inclusive lo, exclusive hi
		if signed {
			hi = new(big.Int).Lsh(big1, uint(bits-1))
			lo = new(big.Int).Neg(hi)
		} else {
			lo = new(big.Int)
			hi = new(big.Int).Lsh(big1, uint(bits))
		}
		if n.Cmp(lo) < 0 || n.Cmp(hi) >= 0 {
			return nil, fmt.Errorf("%s: value %s out of range", typ, n)
		}
		if n.Sign() < 0 {
			n = new(big.Int).Add(n, two256) // two's complement
		}
		return n.FillBytes(make([]byte, 32)), nil
	}

	return nil, fmt.Errorf("unknown type %q", typ)
}

// hexValue decodes a 0x-prefixed hex string.
func hexValue(v interface{}) ([]byte, error) {
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("expected hex string, got %T", v)
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if len(s)%2 == 1 {
		s = "0" + s
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("invalid hex %q", v)
	}
	return b, nil
}

// intValue parses a JSON number or a decimal/0x-hex string, optionally negative.
func intValue(v interface{}) (*big.Int, error) {
	var s string
	switch x := v.(type) {
	case json.Number:
		s = x.String()
	case string:
		s = x
	default:
		return nil, fmt.Errorf("expected integer, got %T", v)
	}
	s = strings.TrimSpace(s)
	neg := strings.HasPrefix(s, "-")
	digits := strings.TrimPrefix(s, "-")
	base := 10
	if strings.HasPrefix(digits, "0x") || strings.HasPrefix(digits, "0X") {
		base, digits = 16, digits[2:]
	}
	n, ok := new(big.Int).SetString(digits, base)
	if !ok || digits == "" || digits[0] == '-' || digits[0] == '+' {
		return nil, fmt.Errorf("invalid integer %q", s)
	}
	if neg {
		n.Neg(n)
	}
	return n, nil
}

func leftPad32(b []byte) []byte {
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}
