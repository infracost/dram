package collected

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Hash is the hex SHA-256 of b.
func Hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Encode is v as compact JSON without HTML escaping, or "" if v does not encode.
func Encode(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// Fingerprint is the Hash of v's Encode, or "" if v does not encode.
func Fingerprint(v any) string {
	s := Encode(v)
	if s == "" {
		return ""
	}
	return Hash([]byte(s))
}
