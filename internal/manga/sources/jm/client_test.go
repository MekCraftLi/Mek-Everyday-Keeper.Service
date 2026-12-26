package jm

import (
	"bytes"
	"crypto/aes"
	"encoding/base64"
	"testing"
)

func TestScrambleNumMatchesProtocol(t *testing.T) {
	if NeedScramble("220980") {
		t.Fatalf("expected aid=220980 to NOT require scramble")
	}
	if !NeedScramble("220981") {
		t.Fatalf("expected aid=220981 to require scramble")
	}
	// Verify deterministic outputs across all 3 aid ranges
	n1 := ScrambleNum("250000", "00001")
	n2 := ScrambleNum("350000", "00001")
	n3 := ScrambleNum("1473370", "00001")
	for _, n := range []int{n1, n2, n3} {
		if n < 2 || n > 20 || n%2 != 0 {
			t.Fatalf("unexpected scramble strip count: %d", n)
		}
	}
}

func TestDecryptDataAES256ECB(t *testing.T) {
	ts := int64(1760000000)
	plain := []byte(`{"id":"1473370","name":"Short Manga Test"}`)
	padLen := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(padLen)}, padLen)...)

	key := []byte(md5Hex("1760000000" + TokenSecretFallback))
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	enc := make([]byte, len(padded))
	for i := 0; i < len(padded); i += aes.BlockSize {
		block.Encrypt(enc[i:i+aes.BlockSize], padded[i:i+aes.BlockSize])
	}
	b64 := base64.StdEncoding.EncodeToString(enc)

	dec, ok := DecryptData(b64, ts)
	if !ok {
		t.Fatalf("expected DecryptData to succeed with fallback secret")
	}
	m, ok := dec.(map[string]any)
	if !ok || m["id"] != "1473370" || m["name"] != "Short Manga Test" {
		t.Fatalf("unexpected decrypted payload: %#v", dec)
	}
}

func TestFavoritesNewestFirst(t *testing.T) {
	c := New(t.TempDir(), nil)
	if !c.FavoritesNewestFirst() {
		t.Fatal("expected JM favorites pages to be newest-first")
	}
}
