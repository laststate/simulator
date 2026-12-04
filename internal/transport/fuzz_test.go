package transport

import (
	"bytes"
	"testing"
)

// FuzzCOBSDecode ensures COBSDecode never panics on arbitrary blocks, and that
// any block produced by COBSEncode round-trips back to the original payload.
func FuzzCOBSDecode(f *testing.F) {
	f.Add(COBSEncode([]byte("hello")))
	f.Add(COBSEncode([]byte{0, 0, 0}))
	f.Add(COBSEncode([]byte{}))
	f.Add([]byte{})
	f.Add([]byte{0x00})
	f.Add([]byte{0xff, 0x00})

	f.Fuzz(func(t *testing.T, block []byte) {
		_, _ = COBSDecode(block) // must never panic
	})
}

// FuzzCOBSRoundTrip checks Encode->Decode identity for arbitrary payloads
// (payloads are capped to keep fuzzing fast).
func FuzzCOBSRoundTrip(f *testing.F) {
	f.Add([]byte("hello"))
	f.Add([]byte{0})
	f.Add([]byte{1, 2, 3, 4, 5})
	f.Fuzz(func(t *testing.T, payload []byte) {
		if len(payload) > 4096 {
			t.Skip()
		}
		encoded := COBSEncode(payload)
		decoded, err := COBSDecode(encoded)
		if err != nil {
			t.Fatalf("COBSDecode(COBSEncode(%x)) error: %v", payload, err)
		}
		if !bytes.Equal(decoded, payload) {
			t.Fatalf("round trip = %x, want %x", decoded, payload)
		}
	})
}
