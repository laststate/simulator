package transport

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/laststate/simulator/internal/lep"
)

func TestCOBSRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 500; i++ {
		orig := make([]byte, rng.Intn(600))
		for j := range orig {
			// Heavy zero content: worst case for COBS.
			if rng.Intn(3) == 0 {
				orig[j] = 0
			} else {
				orig[j] = byte(rng.Intn(256))
			}
		}
		enc := COBSEncode(orig)
		for _, b := range enc[:len(enc)-1] {
			if b == 0 {
				t.Fatal("zero byte inside encoded frame")
			}
		}
		dec, err := COBSDecode(enc)
		if err != nil {
			t.Fatalf("COBSDecode: %v", err)
		}
		if !bytes.Equal(dec, orig) {
			t.Fatalf("round trip mismatch at iteration %d (len %d)", i, len(orig))
		}
	}
}

func TestCOBSEmptyAndAllZeros(t *testing.T) {
	enc := COBSEncode(nil)
	if dec, err := COBSDecode(enc); err != nil || len(dec) != 0 {
		t.Fatalf("empty: %v %v", dec, err)
	}
	zeros := make([]byte, 700)
	dec, err := COBSDecode(COBSEncode(zeros))
	if err != nil || !bytes.Equal(dec, zeros) {
		t.Fatalf("all zeros: err=%v match=%v", err, bytes.Equal(dec, zeros))
	}
}

func TestHTTPBatchUsesRelayContractAndValidatesOutcomes(t *testing.T) {
	envelopes := []*lep.Envelope{
		{EventID: 0x01020304, IdempotencyKey: "sim-stm32-epoch-00000007", Raw: []byte("lep-one")},
		{EventID: 0xa0b0c0d0, Raw: []byte("lep-two")},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/events:batch" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Content-Type"); got != "application/vnd.laststate.batch.v1" {
			t.Errorf("Content-Type = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			return
		}
		events, err := decodeTestBinaryBatch(body)
		if err != nil {
			t.Errorf("decode batch: %v", err)
			return
		}
		if len(events) != 2 || events[0].id != "sim-stm32-epoch-00000007" || string(events[0].payload) != "lep-one" ||
			events[1].id != "evt-a0b0c0d0" || string(events[1].payload) != "lep-two" {
			t.Errorf("decoded events = %#v", events)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"accepted":[{"event_id":"sim-stm32-epoch-00000007"}],"duplicates":[{"event_id":"evt-a0b0c0d0"}]}`)
	}))
	defer server.Close()

	client := NewHTTP(server.URL, "test-token")
	client.Client = server.Client()
	if err := client.SendBatch(t.Context(), envelopes); err != nil {
		t.Fatalf("SendBatch: %v", err)
	}
}

func TestHTTPSendUsesEnvelopeIdempotencyKey(t *testing.T) {
	const key = "sim-stm32-epoch-00000007"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Idempotency-Key"); got != key {
			t.Errorf("Idempotency-Key = %q, want %q", got, key)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	client := NewHTTP(server.URL, "test-token")
	client.Client = server.Client()
	env := &lep.Envelope{EventID: 0x01020304, IdempotencyKey: key, Raw: []byte("lep-one")}
	if err := client.Send(t.Context(), env); err != nil {
		t.Fatalf("Send: %v", err)
	}
}

func TestHTTPBatchRejectsPartialOrMalformedOutcomes(t *testing.T) {
	tests := []struct {
		name     string
		response string
		wantErr  string
	}{
		{
			name:     "rejected event",
			response: `{"accepted":[{"event_id":"evt-01020304"}],"rejected":[{"event_id":"evt-a0b0c0d0","code":"busy","message":"try later","retryable":true}]}`,
			wantErr:  "evt-a0b0c0d0: busy try later",
		},
		{
			name:     "missing event",
			response: `{"accepted":[{"event_id":"evt-01020304"}]}`,
			wantErr:  "omitted event ID",
		},
		{
			name:     "unknown event",
			response: `{"accepted":[{"event_id":"evt-01020304"},{"event_id":"evt-unknown"}],"duplicates":[{"event_id":"evt-a0b0c0d0"}]}`,
			wantErr:  "unknown event ID",
		},
		{
			name:     "duplicate result",
			response: `{"accepted":[{"event_id":"evt-01020304"}],"duplicates":[{"event_id":"evt-01020304"},{"event_id":"evt-a0b0c0d0"}]}`,
			wantErr:  "more than once",
		},
		{
			name:     "invalid JSON",
			response: `not-json`,
			wantErr:  "decode batch response",
		},
	}
	envelopes := []*lep.Envelope{
		{EventID: 0x01020304, Raw: []byte("lep-one")},
		{EventID: 0xa0b0c0d0, Raw: []byte("lep-two")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tt.response)
			}))
			defer server.Close()
			client := NewHTTP(server.URL, "test-token")
			client.Client = server.Client()

			err := client.SendBatch(t.Context(), envelopes)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("SendBatch error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

type testBatchEvent struct {
	id      string
	payload []byte
}

func decodeTestBinaryBatch(raw []byte) ([]testBatchEvent, error) {
	if len(raw) < 12 || string(raw[:4]) != "LSBT" || raw[4] != 1 ||
		raw[5] != 0 || binary.LittleEndian.Uint16(raw[6:8]) != 0 {
		return nil, fmt.Errorf("invalid header")
	}
	count := int(binary.LittleEndian.Uint32(raw[8:12]))
	offset := 12
	events := make([]testBatchEvent, 0, count)
	for i := 0; i < count; i++ {
		if offset+2 > len(raw) {
			return nil, fmt.Errorf("truncated event id length")
		}
		idLen := int(binary.LittleEndian.Uint16(raw[offset : offset+2]))
		offset += 2
		if offset+idLen+4 > len(raw) {
			return nil, fmt.Errorf("truncated event header")
		}
		id := string(raw[offset : offset+idLen])
		offset += idLen
		payloadLen := int(binary.LittleEndian.Uint32(raw[offset : offset+4]))
		offset += 4
		if offset+payloadLen > len(raw) {
			return nil, fmt.Errorf("truncated payload")
		}
		events = append(events, testBatchEvent{id: id, payload: append([]byte(nil), raw[offset:offset+payloadLen]...)})
		offset += payloadLen
	}
	if offset != len(raw) {
		return nil, fmt.Errorf("unexpected trailing data")
	}
	return events, nil
}

// TestTCPLSAKLoop proves the full TCP transport contract against an in-process
// fake relay: COBS framing on the wire, LSAK replies, and ACK dispatching.
func TestTCPLSAKLoop(t *testing.T) {
	listener, err := newFakeRelay()
	if err != nil {
		t.Fatalf("fake relay: %v", err)
	}
	defer listener.Close()

	acks := make(chan uint32, 4)
	tcp := NewTCP(listener.Addr().String(), func(id uint32, status uint8) {
		if status != lep.AckStored {
			t.Errorf("status = %d, want AckStored", status)
		}
		acks <- id
	})
	defer tcp.Close()

	env := &lep.Envelope{
		Raw:     lep.Encode(lep.Version2, lep.TypeCrash, lep.ArchCortexM, 0, 7, 0xCAFEBABE, nil),
		EventID: 0xCAFEBABE,
	}
	if err := tcp.Send(t.Context(), env); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case id := <-acks:
		if id != 0xCAFEBABE {
			t.Fatalf("ack id = %x", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no LSAK received")
	}
}

func TestTCPSendReturnsRelayNACK(t *testing.T) {
	listener, err := newFakeRelayWithAck(lep.NackBusy)
	if err != nil {
		t.Fatalf("fake relay: %v", err)
	}
	defer listener.Close()

	tcp := NewTCP(listener.Addr().String(), nil)
	defer tcp.Close()
	env := &lep.Envelope{
		Raw:     lep.Encode(lep.Version2, lep.TypeCrash, lep.ArchCortexM, 0, 8, 0xCAFEBABE, nil),
		EventID: 0xCAFEBABE,
	}
	err = tcp.Send(t.Context(), env)
	if err == nil || !strings.Contains(err.Error(), "nack-busy") {
		t.Fatalf("Send error = %v, want NACK error", err)
	}
}

func TestTCPSendTimesOutWhenRelayDoesNotAcknowledge(t *testing.T) {
	listener, err := newFakeRelayWithAck(0)
	if err != nil {
		t.Fatalf("fake relay: %v", err)
	}
	defer listener.Close()

	tcp := NewTCP(listener.Addr().String(), nil)
	tcp.ackTimeout = 30 * time.Millisecond
	defer tcp.Close()
	env := &lep.Envelope{
		Raw:     lep.Encode(lep.Version2, lep.TypeCrash, lep.ArchCortexM, 0, 9, 0xCAFEBABE, nil),
		EventID: 0xCAFEBABE,
	}
	err = tcp.Send(t.Context(), env)
	if err == nil || !strings.Contains(err.Error(), "timeout waiting for LSAK") {
		t.Fatalf("Send error = %v, want LSAK timeout", err)
	}
}

func TestTCPSendFailsImmediatelyWhenRelayDisconnects(t *testing.T) {
	listener, err := newFakeRelayWithAck(0xff)
	if err != nil {
		t.Fatalf("fake relay: %v", err)
	}
	defer listener.Close()

	tcp := NewTCP(listener.Addr().String(), nil)
	tcp.ackTimeout = time.Second
	defer tcp.Close()
	env := &lep.Envelope{
		Raw:     lep.Encode(lep.Version2, lep.TypeCrash, lep.ArchCortexM, 0, 10, 0xCAFEBABE, nil),
		EventID: 0xCAFEBABE,
	}
	err = tcp.Send(t.Context(), env)
	if err == nil || !strings.Contains(err.Error(), "connection lost before LSAK") {
		t.Fatalf("Send error = %v, want connection-loss error", err)
	}
}
