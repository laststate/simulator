// Package transport sends LEP envelopes to the Relay gateway over every
// transport the platform supports in demos: HTTP (single + binary batch),
// persistent TCP with COBS framing and LSAK acknowledgements, and
// fire-and-forget UDP datagrams.
package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/laststate/simulator/internal/lep"
)

// Sender is one transport able to deliver one envelope.
type Sender interface {
	Name() string
	Send(ctx context.Context, env *lep.Envelope) error
	Close() error
}

// BatchSender can deliver several envelopes in one binary batch body
// (application/vnd.laststate.batch.v1).
type BatchSender interface {
	SendBatch(ctx context.Context, envelopes []*lep.Envelope) error
}

// ─── HTTP ──────────────────────────────────────────────────────────────────

// HTTP posts single envelopes and binary batches to the Relay HTTP source.
type HTTP struct {
	BaseURL string
	Token   string
	Client  *http.Client
}

func NewHTTP(baseURL, token string) *HTTP {
	return &HTTP{
		BaseURL: baseURL,
		Token:   token,
		Client:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (h *HTTP) Name() string { return "http" }

func (h *HTTP) do(ctx context.Context, method, path, contentType, idemKey string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, h.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+h.Token)
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	return h.Client.Do(req)
}

func (h *HTTP) Send(ctx context.Context, env *lep.Envelope) error {
	resp, err := h.do(ctx, http.MethodPost, "/v1/ingest", "application/octet-stream",
		eventIdempotencyKey(env), bytes.NewReader(env.Raw))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	return nil
}

func (h *HTTP) SendBatch(ctx context.Context, envelopes []*lep.Envelope) error {
	body, eventIDs, err := encodeBinaryBatch(envelopes)
	if err != nil {
		return err
	}

	resp, err := h.do(ctx, http.MethodPost, "/v1/events:batch", "application/vnd.laststate.batch.v1",
		fmt.Sprintf("batch-%d", time.Now().UnixNano()), bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	const maxResponseSize = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return fmt.Errorf("read batch response: %w", err)
	}
	if len(raw) > maxResponseSize {
		return fmt.Errorf("batch response exceeds %d bytes", maxResponseSize)
	}
	var result batchResponse
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("decode batch response: %w", err)
	}
	return validateBatchResponse(eventIDs, result)
}

type batchResponse struct {
	Accepted   []batchReceipt   `json:"accepted"`
	Duplicates []batchReceipt   `json:"duplicates"`
	Rejected   []batchRejection `json:"rejected"`
}

type batchReceipt struct {
	EventID string `json:"event_id"`
}

type batchRejection struct {
	EventID string `json:"event_id"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func encodeBinaryBatch(envelopes []*lep.Envelope) ([]byte, []string, error) {
	if len(envelopes) == 0 || len(envelopes) > 100 {
		return nil, nil, fmt.Errorf("batch size must be between 1 and 100")
	}
	eventIDs := make([]string, len(envelopes))
	total := uint64(12)
	maxInt := uint64(^uint(0) >> 1)
	maxUint32 := uint64(^uint32(0))
	for i, env := range envelopes {
		if env == nil {
			return nil, nil, fmt.Errorf("batch event %d is nil", i)
		}
		eventIDs[i] = eventIdempotencyKey(env)
		if len(eventIDs[i]) > 0xffff || uint64(len(env.Raw)) > maxUint32 {
			return nil, nil, fmt.Errorf("batch event %s exceeds binary format limits", eventIDs[i])
		}
		total += 2 + uint64(len(eventIDs[i])) + 4 + uint64(len(env.Raw))
		if total > maxInt {
			return nil, nil, fmt.Errorf("batch exceeds platform size limit")
		}
	}

	out := make([]byte, int(total))
	copy(out[:4], "LSBT")
	out[4] = 1
	binary.LittleEndian.PutUint32(out[8:12], uint32(len(envelopes)))
	offset := 12
	for i, env := range envelopes {
		binary.LittleEndian.PutUint16(out[offset:offset+2], uint16(len(eventIDs[i])))
		offset += 2
		copy(out[offset:], eventIDs[i])
		offset += len(eventIDs[i])
		binary.LittleEndian.PutUint32(out[offset:offset+4], uint32(len(env.Raw)))
		offset += 4
		copy(out[offset:], env.Raw)
		offset += len(env.Raw)
	}
	return out, eventIDs, nil
}

func eventIdempotencyKey(env *lep.Envelope) string {
	if env.IdempotencyKey != "" {
		return env.IdempotencyKey
	}
	return fmt.Sprintf("evt-%08x", env.EventID)
}

func validateBatchResponse(eventIDs []string, response batchResponse) error {
	expected := make(map[string]struct{}, len(eventIDs))
	for _, id := range eventIDs {
		if _, exists := expected[id]; exists {
			return fmt.Errorf("batch contains duplicate event ID %q", id)
		}
		expected[id] = struct{}{}
	}
	reported := make(map[string]struct{}, len(eventIDs))
	var rejected []string
	check := func(id string) error {
		if _, exists := expected[id]; !exists {
			return fmt.Errorf("batch response contains unknown event ID %q", id)
		}
		if _, exists := reported[id]; exists {
			return fmt.Errorf("batch response contains event ID %q more than once", id)
		}
		reported[id] = struct{}{}
		return nil
	}
	for _, receipt := range response.Accepted {
		if err := check(receipt.EventID); err != nil {
			return err
		}
	}
	for _, receipt := range response.Duplicates {
		if err := check(receipt.EventID); err != nil {
			return err
		}
	}
	for _, item := range response.Rejected {
		if err := check(item.EventID); err != nil {
			return err
		}
		rejected = append(rejected, fmt.Sprintf("%s: %s %s", item.EventID, item.Code, item.Message))
	}
	for _, id := range eventIDs {
		if _, exists := reported[id]; !exists {
			return fmt.Errorf("batch response omitted event ID %q", id)
		}
	}
	if len(rejected) > 0 {
		return fmt.Errorf("batch events rejected: %s", strings.Join(rejected, "; "))
	}
	return nil
}

func (h *HTTP) Capabilities(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.BaseURL+"/v1/ingest/capabilities", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	resp, err := h.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	return nil
}

func (h *HTTP) Close() error { return nil }

// ─── COBS ──────────────────────────────────────────────────────────────────

// COBSEncode applies Consistent Overhead Byte Stuffing and appends the
// trailing zero delimiter: [encoded frame] 0x00. The Relay COBS source
// decoder splits stream bytes on the same delimiter.
func COBSEncode(frame []byte) []byte {
	out := make([]byte, 0, len(frame)+len(frame)/254+2)
	codeIdx := 0
	code := byte(1)
	out = append(out, 0) // placeholder for the first code
	for _, b := range frame {
		if b == 0 {
			out[codeIdx] = code
			codeIdx = len(out)
			code = 1
			out = append(out, 0)
			continue
		}
		out = append(out, b)
		code++
		if code == 0xFF {
			out[codeIdx] = code
			codeIdx = len(out)
			code = 1
			out = append(out, 0)
		}
	}
	out[codeIdx] = code
	return append(out, 0)
}

// COBSDecode strips COBS overhead from a delimiter-terminated block. Used by
// tests to prove encoder compatibility with the classic algorithm.
func COBSDecode(block []byte) ([]byte, error) {
	if len(block) < 2 {
		return nil, fmt.Errorf("cobs: short block")
	}
	if block[len(block)-1] != 0 {
		return nil, fmt.Errorf("cobs: missing delimiter")
	}
	data := block[:len(block)-1]
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		code := data[i]
		if code == 0 || i+int(code) > len(data) {
			return nil, fmt.Errorf("cobs: bad code %d at %d", code, i)
		}
		i++
		out = append(out, data[i:i+int(code)-1]...)
		i += int(code) - 1
		if code < 0xFF && i < len(data) {
			out = append(out, 0)
		}
	}
	return out, nil
}

// ─── TCP + LSAK ────────────────────────────────────────────────────────────

// AckHandler is called once per LSAK frame received from the Relay.
type AckHandler func(eventID uint32, status uint8)

type ackResult struct {
	status uint8
	err    error
}

// TCP maintains one persistent connection to the Relay TCP source, frames
// envelopes with COBS, and waits for their correlated LSAK acknowledgements.
type TCP struct {
	Addr    string
	Handler AckHandler

	mu         sync.Mutex
	writeMu    sync.Mutex
	conn       net.Conn
	pending    map[uint32]chan ackResult
	ackTimeout time.Duration
	closed     bool
}

func NewTCP(addr string, handler AckHandler) *TCP {
	return &TCP{
		Addr:       addr,
		Handler:    handler,
		pending:    make(map[uint32]chan ackResult),
		ackTimeout: 10 * time.Second,
	}
}

func (t *TCP) Name() string { return "tcp" }

func (t *TCP) ensureConn(ctx context.Context) (net.Conn, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, fmt.Errorf("tcp: closed")
	}
	if t.conn != nil {
		return t.conn, nil
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", t.Addr)
	if err != nil {
		return nil, err
	}
	t.conn = conn
	go t.readAcks(conn)
	return conn, nil
}

func (t *TCP) readAcks(conn net.Conn) {
	buf := make([]byte, 4096)
	var carry []byte
	for {
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
		n, err := conn.Read(buf)
		if n > 0 {
			carry = append(carry, buf[:n]...)
			for len(carry) >= lep.LSAKSize {
				frame := carry[:lep.LSAKSize]
				id, status, err := lep.ParseLSAK(frame)
				if err != nil {
					// Not a clean LSAK boundary: drop one byte and resync.
					carry = carry[1:]
					continue
				}
				carry = carry[lep.LSAKSize:]
				t.mu.Lock()
				pending := t.pending[id]
				delete(t.pending, id)
				t.mu.Unlock()
				if pending != nil {
					pending <- ackResult{status: status}
				}
				if t.Handler != nil {
					t.Handler(id, status)
				}
			}
		}
		if err != nil {
			t.failConnection(conn, fmt.Errorf("tcp: connection lost before LSAK: %w", err))
			return
		}
	}
}

func (t *TCP) Send(ctx context.Context, env *lep.Envelope) error {
	if env == nil {
		return fmt.Errorf("tcp: nil envelope")
	}
	conn, err := t.ensureConn(ctx)
	if err != nil {
		return err
	}
	ack := make(chan ackResult, 1)
	t.mu.Lock()
	if t.closed || t.conn != conn {
		t.mu.Unlock()
		return fmt.Errorf("tcp: connection unavailable")
	}
	if _, exists := t.pending[env.EventID]; exists {
		t.mu.Unlock()
		return fmt.Errorf("tcp: event %08x already awaiting LSAK", env.EventID)
	}
	t.pending[env.EventID] = ack
	t.mu.Unlock()

	t.writeMu.Lock()
	deadline := time.Now().Add(10 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetWriteDeadline(deadline)
	frame := COBSEncode(env.Raw)
	for len(frame) > 0 {
		n, writeErr := conn.Write(frame)
		if writeErr != nil {
			err = writeErr
			break
		}
		if n == 0 {
			err = io.ErrShortWrite
			break
		}
		frame = frame[n:]
	}
	t.writeMu.Unlock()
	if err != nil {
		t.failConnection(conn, fmt.Errorf("tcp: write failed before LSAK: %w", err))
		return err
	}

	timeout := t.ackTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-ack:
		if result.err != nil {
			return result.err
		}
		if result.status != lep.AckStored && result.status != lep.AckDuplicate {
			return fmt.Errorf("tcp: relay returned %s for event %08x", lep.AckName(result.status), env.EventID)
		}
		return nil
	case <-ctx.Done():
		t.removePending(env.EventID, ack)
		return ctx.Err()
	case <-timer.C:
		t.removePending(env.EventID, ack)
		return fmt.Errorf("tcp: timeout waiting for LSAK for event %08x", env.EventID)
	}
}

func (t *TCP) removePending(eventID uint32, ack chan ackResult) {
	t.mu.Lock()
	if t.pending[eventID] == ack {
		delete(t.pending, eventID)
	}
	t.mu.Unlock()
}

func (t *TCP) failConnection(conn net.Conn, cause error) {
	var pending []chan ackResult
	t.mu.Lock()
	if t.conn == conn {
		t.conn = nil
		for id, ch := range t.pending {
			pending = append(pending, ch)
			delete(t.pending, id)
		}
	}
	t.mu.Unlock()
	_ = conn.Close()
	for _, ch := range pending {
		ch <- ackResult{err: cause}
	}
}

func (t *TCP) Close() error {
	t.mu.Lock()
	t.closed = true
	pending := make([]chan ackResult, 0, len(t.pending))
	for id, ch := range t.pending {
		pending = append(pending, ch)
		delete(t.pending, id)
	}
	conn := t.conn
	t.conn = nil
	t.mu.Unlock()
	for _, ch := range pending {
		ch <- ackResult{err: fmt.Errorf("tcp: closed before LSAK")}
	}
	if conn != nil {
		_ = conn.Close()
	}
	return nil
}

// ─── UDP ───────────────────────────────────────────────────────────────────

// UDP sends each envelope as one raw datagram, like a low-power radio
// uplink: no connection, no acknowledgement, best effort.
type UDP struct {
	Addr string
	conn *net.UDPConn
}

func NewUDP(addr string) (*UDP, error) {
	raddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return nil, err
	}
	return &UDP{Addr: addr, conn: conn}, nil
}

func (u *UDP) Name() string { return "udp" }

func (u *UDP) Send(_ context.Context, env *lep.Envelope) error {
	_, err := u.conn.Write(env.Raw)
	return err
}

func (u *UDP) Close() error { return u.conn.Close() }
