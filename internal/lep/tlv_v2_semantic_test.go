package lep

import (
	"encoding/binary"
	"testing"
)

func u16le(n uint16) []byte { b := make([]byte, 2); binary.LittleEndian.PutUint16(b, n); return b }

func u32le(n uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, n); return b }

// Semantic TLV 16/23/24: consumer parses + asserts FIELDS, registry-exact.
func TestTLVV2Semantic(t *testing.T) {
	// TLV16 CPU64 complete (292 bytes)
	cpu64 := []byte{1, 0x01, 5, 8}
	regs := make([]byte, 36*8)
	binary.LittleEndian.PutUint64(regs[2*8:], 0xdeadbeef)
	binary.LittleEndian.PutUint64(regs[31*8:], 0x1234567890abcdef)
	binary.LittleEndian.PutUint64(regs[32*8:], 0x8000000000000001) // mstatus
	binary.LittleEndian.PutUint64(regs[33*8:], 2)                  // mcause
	binary.LittleEndian.PutUint64(regs[34*8:], 0xfeed)             // mtval
	binary.LittleEndian.PutUint64(regs[35*8:], 0x1000)             // mepc
	cpu64 = append(cpu64, regs...)
	if len(cpu64) != 292 {
		t.Fatalf("cpu64 len=%d", len(cpu64))
	}

	// TLV23 POWERFAIL_SEAL (13 bytes)
	seal := []byte{1, 1, 1}
	seal = append(seal, u16le(3300)...)
	seal = append(seal, u32le(7)...)
	seal = append(seal, u32le(0xdeadbeef)...)
	if len(seal) != 13 {
		t.Fatalf("seal len=%d", len(seal))
	}

	// TLV24 CAPABILITIES (8 bytes)
	caps := []byte{1, 2, 5, 0}
	caps = append(caps, u32le(0x00000109)...)
	if len(caps) != 8 {
		t.Fatalf("caps len=%d", len(caps))
	}

	stream := EncodeTLVs([]TLV{
		{Type: 16, Value: cpu64},
		{Type: 23, Value: seal},
		{Type: 24, Value: caps},
	})
	parsed, err := ParseTLVs(stream)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 3 {
		t.Fatalf("want 3 tlvs got %d", len(parsed))
	}

	// TLV16 fields
	c := parsed[0]
	if c.Type != 16 || len(c.Value) != 292 {
		t.Fatalf("tlv16 %d %d", c.Type, len(c.Value))
	}
	v := c.Value
	if v[0] != 1 || v[1] != 0x01 || v[2] != 5 || v[3] != 8 {
		t.Fatalf("cpu64 header %v", v[:4])
	}
	if binary.LittleEndian.Uint64(v[4+2*8:]) != 0xdeadbeef || binary.LittleEndian.Uint64(v[4+31*8:]) != 0x1234567890abcdef {
		t.Fatal("cpu64 registers wrong")
	}
	if binary.LittleEndian.Uint64(v[4+32*8:]) != 0x8000000000000001 || binary.LittleEndian.Uint64(v[4+33*8:]) != 2 ||
		binary.LittleEndian.Uint64(v[4+34*8:]) != 0xfeed || binary.LittleEndian.Uint64(v[4+35*8:]) != 0x1000 {
		t.Fatal("cpu64 CSRs wrong")
	}

	// TLV23 fields
	s := parsed[1]
	if s.Type != 23 || len(s.Value) != 13 {
		t.Fatalf("tlv23 %d %d", s.Type, len(s.Value))
	}
	sv := s.Value
	if sv[0] != 1 || sv[1] != 1 || sv[2] != 1 || binary.LittleEndian.Uint16(sv[3:]) != 3300 ||
		binary.LittleEndian.Uint32(sv[5:]) != 7 || binary.LittleEndian.Uint32(sv[9:]) != 0xdeadbeef {
		t.Fatalf("tlv23 fields %v", sv)
	}

	// TLV24 fields
	cp := parsed[2]
	if cp.Type != 24 || len(cp.Value) != 8 {
		t.Fatalf("tlv24 %d %d", cp.Type, len(cp.Value))
	}
	cv := cp.Value
	if cv[0] != 1 || cv[1] != 2 || cv[2] != 5 || binary.LittleEndian.Uint32(cv[4:]) != 0x00000109 {
		t.Fatalf("tlv24 fields %v", cv)
	}
}

func TestTLV16CPU64UnavailableSemantic(t *testing.T) {
	stream := EncodeTLVs([]TLV{{Type: 16, Value: []byte{1, 0x02, 5, 8}}})
	parsed, err := ParseTLVs(stream)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed[0].Value) != 4 || parsed[0].Value[1] != 0x02 {
		t.Fatal("unavailable CPU64 must not infer upper words")
	}
}

func TestParseTLVsRejectsIllegal(t *testing.T) {
	if _, err := ParseTLVs([]byte{0, 0, 1, 0, 0xff}); err == nil {
		t.Fatal("type 0 must be rejected")
	}
	if _, err := ParseTLVs([]byte{1, 0, 4, 0, 0xff}); err == nil {
		t.Fatal("truncated value must be rejected")
	}
}
