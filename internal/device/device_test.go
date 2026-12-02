package device

import (
	"testing"

	"github.com/laststate/simulator/internal/lep"
)

func TestGenerateProducesValidEnvelopes(t *testing.T) {
	fleet := DefaultFleet(5, 32)
	kinds := []FaultKind{FaultNone, FaultHardFault, FaultAssert, FaultWatchdog, FaultPeripheral, FaultBrownout}

	for _, dev := range fleet {
		prevSeq := uint32(0)
		for _, kind := range kinds {
			env := dev.Generate(kind, false)
			if err := lep.Validate(env.Raw); err != nil {
				t.Fatalf("%s %v: %v", dev.ID(), kind, err)
			}
			if env.Seq <= prevSeq {
				t.Fatalf("%s: sequence not monotonic (%d after %d)", dev.ID(), env.Seq, prevSeq)
			}
			prevSeq = env.Seq
			if env.Summary == "" {
				t.Fatalf("%s: empty summary", dev.ID())
			}
		}
	}
}

func TestGeneratedEventsHaveStableUniqueDeliveryIDs(t *testing.T) {
	firstDevice := New(Profile{DeviceID: "device-a", Architecture: lep.ArchCortexM}, TransportHTTP, 8)
	secondDevice := New(Profile{DeviceID: "device-b", Architecture: lep.ArchCortexM}, TransportHTTP, 8)
	first := firstDevice.Generate(FaultNone, false)
	second := firstDevice.Generate(FaultNone, false)
	other := secondDevice.Generate(FaultNone, false)

	if first.IdempotencyKey == "" || first.IdempotencyKey == second.IdempotencyKey {
		t.Fatalf("same-device idempotency keys are not unique: %q, %q", first.IdempotencyKey, second.IdempotencyKey)
	}
	if first.IdempotencyKey == other.IdempotencyKey {
		t.Fatalf("cross-device idempotency key collision: %q", first.IdempotencyKey)
	}
}

func TestGenerateCoversAllTransports(t *testing.T) {
	fleet := DefaultFleet(5, 32)
	seen := map[TransportKind]bool{}
	for _, dev := range fleet {
		seen[dev.Transport] = true
	}
	for _, want := range []TransportKind{TransportHTTP, TransportTCP, TransportUDP} {
		if !seen[want] {
			t.Fatalf("default fleet missing transport %s", want)
		}
	}
}

func TestOfflineBufferFIFOAndOverflow(t *testing.T) {
	dev := New(Profile{DeviceID: "buf-test", Architecture: lep.ArchCortexM}, TransportHTTP, 4)

	for i := 0; i < 6; i++ {
		dev.Park(&lep.Envelope{EventID: uint32(i)})
	}
	if got := dev.Stats.Dropped.Load(); got != 2 {
		t.Fatalf("dropped = %d, want 2 (cap 4, parked 6)", got)
	}
	drained := dev.Drain()
	if len(drained) != 4 {
		t.Fatalf("drained = %d, want 4", len(drained))
	}
	if drained[0].EventID != 2 || drained[3].EventID != 5 {
		t.Fatalf("FIFO order broken: %v", []uint32{drained[0].EventID, drained[3].EventID})
	}
	if dev.BufferDepth() != 0 {
		t.Fatal("buffer not cleared after drain")
	}
}

func TestRestoreFrontPreservesUndeliveredFIFOBeforeNewEvidence(t *testing.T) {
	dev := New(Profile{DeviceID: "restore-test", Architecture: lep.ArchCortexM}, TransportHTTP, 4)
	for i := uint32(1); i <= 3; i++ {
		dev.Park(&lep.Envelope{EventID: i})
	}
	parked := dev.Drain()
	dev.Park(&lep.Envelope{EventID: 4})

	dev.RestoreFront(parked[1:])
	restored := dev.Drain()
	if len(restored) != 3 || restored[0].EventID != 2 || restored[1].EventID != 3 || restored[2].EventID != 4 {
		t.Fatalf("restored FIFO = %v", eventIDs(restored))
	}
}

func TestRestoreFrontAppliesNewestWinsCapacity(t *testing.T) {
	dev := New(Profile{DeviceID: "restore-overflow-test", Architecture: lep.ArchCortexM}, TransportHTTP, 3)
	dev.Park(&lep.Envelope{EventID: 1})
	dev.Park(&lep.Envelope{EventID: 2})
	parked := dev.Drain()
	dev.Park(&lep.Envelope{EventID: 3})
	dev.Park(&lep.Envelope{EventID: 4})

	dev.RestoreFront(parked)
	restored := dev.Drain()
	if len(restored) != 3 || restored[0].EventID != 2 || restored[1].EventID != 3 || restored[2].EventID != 4 {
		t.Fatalf("restored FIFO = %v", eventIDs(restored))
	}
	if got := dev.Stats.Dropped.Load(); got != 1 {
		t.Fatalf("dropped = %d, want 1", got)
	}
}

func eventIDs(envelopes []*lep.Envelope) []uint32 {
	ids := make([]uint32, len(envelopes))
	for i, env := range envelopes {
		ids[i] = env.EventID
	}
	return ids
}

func TestForceBootIncrementsBootCountAndRecharges(t *testing.T) {
	dev := New(Profile{DeviceID: "boot-test", Architecture: lep.ArchRISCV}, TransportUDP, 8)
	before := dev.BootCount
	dev.BatteryMV = 2950

	env := dev.Generate(FaultNone, true)
	if err := lep.Validate(env.Raw); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if env.Type != lep.TypeReset {
		t.Fatalf("boot event type = %d, want reset", env.Type)
	}
	if dev.BootCount != before+1 {
		t.Fatalf("boot count %d -> %d", before, dev.BootCount)
	}
	if dev.BatteryMV < 3300 {
		t.Fatalf("battery not recharged on boot: %dmV", dev.BatteryMV)
	}
}

func TestConcurrentGenerateAndPark(t *testing.T) {
	dev := New(Profile{DeviceID: "race-test", Architecture: lep.ArchXtensa}, TransportTCP, 128)
	done := make(chan struct{})
	go func() {
		for i := 0; i < 200; i++ {
			dev.Park(dev.Generate(FaultNone, false))
		}
		close(done)
	}()
	for i := 0; i < 200; i++ {
		dev.Drain()
		_ = dev.Generate(FaultHardFault, false)
	}
	<-done
}
