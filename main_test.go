package main

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/laststate/simulator/internal/device"
	"github.com/laststate/simulator/internal/lep"
	"github.com/laststate/simulator/internal/report"
	"github.com/laststate/simulator/internal/transport"
)

var (
	flushMetricsOnce sync.Once
	flushMetrics     *report.Metrics
)

type scriptedSender struct {
	calls  []uint32
	failID uint32
	cancel context.CancelFunc
}

func TestLoadConfigCapsBatchSizeAtRelayLimit(t *testing.T) {
	t.Setenv("SIMULATOR_BATCH_SIZE", "101")
	if got := loadConfig().BatchSize; got != 100 {
		t.Fatalf("batch size = %d, want capped at 100", got)
	}
}

func (s *scriptedSender) Name() string { return "scripted" }

func (s *scriptedSender) Send(ctx context.Context, env *lep.Envelope) error {
	s.calls = append(s.calls, env.EventID)
	if s.cancel != nil {
		s.cancel()
		return ctx.Err()
	}
	if env.EventID == s.failID {
		return errors.New("relay unavailable")
	}
	return nil
}

func (s *scriptedSender) Close() error { return nil }

func TestFlushRetainsFailedTailAndCancellationInOrder(t *testing.T) {
	flushMetricsOnce.Do(func() {
		flushMetrics = report.NewMetrics()
	})
	dev := device.New(device.Profile{DeviceID: "flush-test", Architecture: lep.ArchCortexM}, device.TransportHTTP, 8)
	for id := uint32(1); id <= 3; id++ {
		dev.Park(&lep.Envelope{EventID: id})
	}
	sender := &scriptedSender{failID: 2}

	flush(context.Background(), dev, map[device.TransportKind]transport.Sender{device.TransportHTTP: sender}, flushMetrics)
	if len(sender.calls) != 2 || sender.calls[0] != 1 || sender.calls[1] != 2 {
		t.Fatalf("send order = %v, want [1 2]", sender.calls)
	}
	retained := dev.Drain()
	if len(retained) != 2 || retained[0].EventID != 2 || retained[1].EventID != 3 {
		t.Fatalf("retained after failure = %v, want [2 3]", eventIDsForTest(retained))
	}
	if got := dev.Stats.Accepted.Load(); got != 1 {
		t.Fatalf("accepted = %d, want 1", got)
	}

	cancelDev := device.New(device.Profile{DeviceID: "flush-cancel-test", Architecture: lep.ArchCortexM}, device.TransportHTTP, 8)
	for id := uint32(4); id <= 6; id++ {
		cancelDev.Park(&lep.Envelope{EventID: id})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancelSender := &scriptedSender{cancel: cancel}
	flush(ctx, cancelDev, map[device.TransportKind]transport.Sender{device.TransportHTTP: cancelSender}, flushMetrics)
	cancelled := cancelDev.Drain()
	if len(cancelled) != 3 || cancelled[0].EventID != 4 || cancelled[1].EventID != 5 || cancelled[2].EventID != 6 {
		t.Fatalf("retained after cancellation = %v, want [4 5 6]", eventIDsForTest(cancelled))
	}
}

func eventIDsForTest(envelopes []*lep.Envelope) []uint32 {
	ids := make([]uint32, len(envelopes))
	for i, env := range envelopes {
		ids[i] = env.EventID
	}
	return ids
}
