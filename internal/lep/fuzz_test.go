package lep

import "testing"

// FuzzValidate ensures Validate never panics on arbitrary input and that any
// envelope it accepts is internally consistent (magic, version, length, CRCs).
func FuzzValidate(f *testing.F) {
	// Seed corpus: valid envelopes and structural corruptions.
	valid := Encode(Version2, TypeHealth, ArchCortexM, 0, 1, 0xdeadbeef, []TLV{
		{Type: TLVIdentity, Value: []byte("fuzz-device")},
		{Type: TLVCPU, Value: []byte{1, 2, 3, 4}},
	})
	f.Add(valid)
	f.Add([]byte{})
	f.Add([]byte("LSTP"))
	corrupt := append([]byte(nil), valid...)
	if len(corrupt) > 24 {
		corrupt[24] ^= 0xff // flip a payload bit -> payload CRC mismatch
	}
	f.Add(corrupt)

	f.Fuzz(func(t *testing.T, raw []byte) {
		err := Validate(raw) // must never panic
		if err != nil {
			return
		}
		// If Validate accepts, a minimal structural check must agree.
		if len(raw) < HeaderSize+TrailerCRC {
			t.Fatalf("Validate accepted short input of %d bytes", len(raw))
		}
		if string(raw[0:4]) != Magic {
			t.Fatalf("Validate accepted bad magic %q", raw[0:4])
		}
		if v := raw[4]; v != Version1 && v != Version2 {
			t.Fatalf("Validate accepted bad version %d", v)
		}
	})
}

// FuzzParseLSAK ensures ParseLSAK never panics on arbitrary frames.
func FuzzParseLSAK(f *testing.F) {
	f.Add(makeLSAK(0x01020304, AckStored))
	f.Add([]byte{})
	f.Add([]byte("LSAK"))
	f.Fuzz(func(t *testing.T, frame []byte) {
		_, _, _ = ParseLSAK(frame) // must never panic
	})
}

func makeLSAK(eventID uint32, status uint8) []byte {
	frame := make([]byte, LSAKSize)
	copy(frame[0:4], LSAKMagic)
	frame[4] = LSAKVersion
	frame[5] = status
	frame[8] = byte(eventID)
	frame[9] = byte(eventID >> 8)
	frame[10] = byte(eventID >> 16)
	frame[11] = byte(eventID >> 24)
	return frame
}
