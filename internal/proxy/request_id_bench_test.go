package proxy

import (
	"crypto/rand"
	"encoding/hex"
	"testing"
)

func BenchmarkNewRequestID(b *testing.B) {
	b.ReportAllocs()

	for b.Loop() {
		_, err := NewRequestID()
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRandomBytes(b *testing.B) {
	b.ReportAllocs()

	var randomBytes [16]byte

	for b.Loop() {
		if _, err := rand.Read(randomBytes[:]); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHexEncoding(b *testing.B) {
	b.ReportAllocs()

	var randomBytes [16]byte

	if _, err := rand.Read(randomBytes[:]); err != nil {
		b.Fatal(err)
	}

	for b.Loop() {
		_ = hex.EncodeToString(randomBytes[:])
	}
}
