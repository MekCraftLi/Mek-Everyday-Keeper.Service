package pica

import (
	"testing"
)

func TestSignDeterministicHex(t *testing.T) {
	sig1 := Sign("categories", "GET", "1700000000", "0123456789abcdef0123456789abcdef")
	sig2 := Sign("categories", "get", "1700000000", "0123456789abcdef0123456789abcdef")
	if len(sig1) != 64 {
		t.Fatalf("expected 64-char sha256 hmac hex, got %d", len(sig1))
	}
	if sig1 != sig2 {
		t.Fatalf("expected case-insensitive signing match, got %s vs %s", sig1, sig2)
	}
}
