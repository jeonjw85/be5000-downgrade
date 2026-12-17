package tftp

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startTestServer(t *testing.T, file string, stage int, events chan Event, retries int, timeout time.Duration) (*Server, context.CancelFunc) {
	t.Helper()
	srv := New(Config{
		Addr:     "127.0.0.1:0",
		ServerIP: "127.0.0.1",
		Retries:  retries,
		Timeout:  timeout,
		Provider: func() Source { return Source{Stage: stage, Path: file} },
		Events:   events,
	})
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Errorf("Serve did not return after cancel")
		}
	})
	return srv, cancel
}

func writeTemp(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fw.bin")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func dialClient(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func rrqPacket(filename, mode string, opts ...string) []byte {
	b := []byte{0, 1}
	b = append(b, filename...)
	b = append(b, 0)
	b = append(b, mode...)
	b = append(b, 0)
	for _, o := range opts {
		b = append(b, o...)
		b = append(b, 0)
	}
	return b
}

func recvPacket(t *testing.T, c *net.UDPConn, timeout time.Duration) ([]byte, *net.UDPAddr) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 70000)
	n, addr, err := c.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("recv: %v", err)
	}
	return append([]byte(nil), buf[:n]...), addr
}

func ackPacket(block uint16) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint16(b[0:2], 4)
	binary.BigEndian.PutUint16(b[2:4], block)
	return b
}

type transferResult struct {
	data     []byte
	oack     map[string]string
	firstErr []byte
}

// runClient performs a full read transfer. If dropFirstData is true the first
// DATA packet is ignored (no ACK) to exercise retransmission.
func runClient(t *testing.T, srv *Server, filename string, opts []string, dropFirstData bool) transferResult {
	t.Helper()
	c := dialClient(t)
	_, err := c.WriteToUDP(rrqPacket(filename, "octet", opts...), srv.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	var res transferResult
	pkt, addr := recvPacket(t, c, 2*time.Second)
	op := binary.BigEndian.Uint16(pkt[:2])
	if op == 5 {
		res.firstErr = pkt
		return res
	}
	if op == 6 {
		res.oack = parseOpts(pkt[2:])
		if _, err := c.WriteToUDP(ackPacket(0), addr); err != nil {
			t.Fatal(err)
		}
		pkt, addr = recvPacket(t, c, 2*time.Second)
	}
	expectedBlock := uint16(1)
	dropped := false
	var buf bytes.Buffer
	for {
		op = binary.BigEndian.Uint16(pkt[:2])
		if op == 5 {
			res.firstErr = pkt
			return res
		}
		if op != 3 {
			t.Fatalf("unexpected opcode %d", op)
		}
		block := binary.BigEndian.Uint16(pkt[2:4])
		data := pkt[4:]
		if dropFirstData && !dropped && block == 1 && len(data) > 0 {
			dropped = true
			pkt, addr = recvPacket(t, c, 2*time.Second)
			continue
		}
		if block != expectedBlock {
			t.Fatalf("block = %d, want %d", block, expectedBlock)
		}
		buf.Write(data)
		if _, err := c.WriteToUDP(ackPacket(block), addr); err != nil {
			t.Fatal(err)
		}
		// We don't know the negotiated block size here; stop when server stops sending.
		_ = c.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
		nextBuf := make([]byte, 70000)
		n, nextAddr, err := c.ReadFromUDP(nextBuf)
		if err != nil {
			break
		}
		pkt, addr = append([]byte(nil), nextBuf[:n]...), nextAddr
		expectedBlock++
	}
	res.data = buf.Bytes()
	return res
}

func parseOpts(b []byte) map[string]string {
	out := map[string]string{}
	parts := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	for i := 0; i+1 < len(parts); i += 2 {
		out[parts[i]] = parts[i+1]
	}
	return out
}

func TestServeTransfersFileWithoutOACK(t *testing.T) {
	data := bytes.Repeat([]byte("A"), 1024)
	file := writeTemp(t, data)
	events := make(chan Event, 64)
	srv, _ := startTestServer(t, file, 1, events, 3, 100*time.Millisecond)
	res := runClient(t, srv, "C0A81F01.img", nil, false)
	if res.firstErr != nil {
		t.Fatalf("server error: %v", res.firstErr)
	}
	if !bytes.Equal(res.data, data) {
		t.Fatalf("got %d bytes, want %d", len(res.data), len(data))
	}
	var kinds []EventKind
	deadline := time.After(time.Second)
	for len(kinds) < 3 {
		select {
		case ev := <-events:
			kinds = append(kinds, ev.Kind)
			if ev.Stage != 1 || ev.Total != int64(len(data)) {
				t.Errorf("bad event: %+v", ev)
			}
		case <-deadline:
			t.Fatalf("events: %v", kinds)
		}
	}
	if kinds[0] != EventStarted || kinds[len(kinds)-1] != EventDone {
		t.Fatalf("event kinds = %v", kinds)
	}
	foundProgress := false
	for _, k := range kinds {
		if k == EventProgress {
			foundProgress = true
		}
	}
	if !foundProgress {
		t.Fatalf("no progress event: %v", kinds)
	}
}

func TestOACKOptions(t *testing.T) {
	data := bytes.Repeat([]byte("B"), 3000)
	file := writeTemp(t, data)
	srv, _ := startTestServer(t, file, 2, nil, 3, 100*time.Millisecond)
	res := runClient(t, srv, "fw.bin", []string{"blksize", "1468", "timeout", "3", "tsize", "1"}, false)
	if res.firstErr != nil {
		t.Fatalf("server error: %v", res.firstErr)
	}
	if res.oack["blksize"] != "1468" || res.oack["timeout"] != "3" || res.oack["tsize"] != "3000" {
		t.Fatalf("oack = %v", res.oack)
	}
	if !bytes.Equal(res.data, data) {
		t.Fatalf("got %d bytes", len(res.data))
	}
}

func TestInvalidOptionsIgnored(t *testing.T) {
	data := bytes.Repeat([]byte("C"), 1500)
	file := writeTemp(t, data)
	srv, _ := startTestServer(t, file, 1, nil, 3, 100*time.Millisecond)
	for _, opts := range [][]string{
		{"blksize", "1"},
		{"blksize", "70000"},
		{"timeout", "0"},
		{"timeout", "999"},
		{"blksize", "1", "blksize", "1468", "unknown", "x"},
	} {
		res := runClient(t, srv, "x", opts, false)
		if res.firstErr != nil {
			t.Fatalf("opts %v: server error %v", opts, res.firstErr)
		}
		if !bytes.Equal(res.data, data) {
			t.Fatalf("opts %v: got %d bytes", opts, len(res.data))
		}
	}
}

func TestRetransmitOnLostAck(t *testing.T) {
	data := bytes.Repeat([]byte("D"), 2000)
	file := writeTemp(t, data)
	events := make(chan Event, 64)
	srv, _ := startTestServer(t, file, 1, events, 3, 40*time.Millisecond)
	res := runClient(t, srv, "fw.bin", []string{"blksize", "512"}, true)
	if res.firstErr != nil {
		t.Fatalf("server error: %v", res.firstErr)
	}
	if !bytes.Equal(res.data, data) {
		t.Fatalf("got %d bytes, want %d", len(res.data), len(data))
	}
}

func TestWRQRejected(t *testing.T) {
	file := writeTemp(t, []byte("x"))
	srv, _ := startTestServer(t, file, 1, nil, 2, 50*time.Millisecond)
	c := dialClient(t)
	pkt := []byte{0, 2}
	pkt = append(pkt, "file\x00octet\x00"...)
	if _, err := c.WriteToUDP(pkt, srv.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	resp, _ := recvPacket(t, c, time.Second)
	if binary.BigEndian.Uint16(resp[:2]) != 5 || binary.BigEndian.Uint16(resp[2:4]) != 2 {
		t.Fatalf("expected error code 2, got %v", resp)
	}
	// Server must stay alive.
	res := runClient(t, srv, "f", nil, false)
	if !bytes.Equal(res.data, []byte("x")) {
		t.Fatalf("server did not survive WRQ: %v", res.firstErr)
	}
}

func TestClientAbortTimeoutKeepsServerAlive(t *testing.T) {
	data := bytes.Repeat([]byte("E"), 2000)
	file := writeTemp(t, data)
	events := make(chan Event, 64)
	srv, _ := startTestServer(t, file, 1, events, 1, 30*time.Millisecond)
	abandon := dialClient(t)
	if _, err := abandon.WriteToUDP(rrqPacket("f", "octet"), srv.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	_, _ = recvPacket(t, abandon, time.Second)
	// Never ACK; wait for failed event.
	select {
	case ev := <-events:
		for ev.Kind != EventFailed {
			ev = <-events
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no failed event")
	}
	res := runClient(t, srv, "f", nil, false)
	if res.firstErr != nil || !bytes.Equal(res.data, data) {
		t.Fatalf("server not alive after timeout: %v", res.firstErr)
	}
}

func TestFilenameIgnoredAndProviderStage(t *testing.T) {
	data := []byte("stage-data")
	file := writeTemp(t, data)
	var stage int = 3
	srv := New(Config{Addr: "127.0.0.1:0", ServerIP: "127.0.0.1", Retries: 2, Timeout: 100 * time.Millisecond, Provider: func() Source { return Source{Stage: stage, Path: file} }})
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); srv.Close() }()
	go srv.Serve(ctx)
	for _, name := range []string{"C0A81F01.img", "C0A81F05", "anything"} {
		res := runClient(t, srv, name, nil, false)
		if res.firstErr != nil || !bytes.Equal(res.data, data) {
			t.Fatalf("name %s failed: %v", name, res.firstErr)
		}
	}
}

func TestServeCancel(t *testing.T) {
	file := writeTemp(t, []byte("x"))
	srv, cancel := startTestServer(t, file, 1, nil, 2, 50*time.Millisecond)
	cancel()
	_ = srv.Close()
}

func TestProgressDroppedWhenChannelFull(t *testing.T) {
	events := make(chan Event) // unbuffered, no reader
	srv := New(Config{Addr: "127.0.0.1:0", Events: events})
	done := make(chan struct{})
	go func() {
		srv.emit(context.Background(), Event{Kind: EventProgress, Stage: 1, Sent: 1, Total: 1})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("emit(EventProgress) blocked on full channel")
	}
}

func TestDuplicateOptionFirstValidWins(t *testing.T) {
	data := bytes.Repeat([]byte("F"), 2000)
	file := writeTemp(t, data)
	srv, _ := startTestServer(t, file, 1, nil, 3, 100*time.Millisecond)
	res := runClient(t, srv, "fw.bin", []string{"blksize", "1468", "blksize", "512"}, false)
	if res.firstErr != nil {
		t.Fatalf("server error: %v", res.firstErr)
	}
	if res.oack["blksize"] != "1468" {
		t.Fatalf("duplicate blksize = %q, want first valid value 1468", res.oack["blksize"])
	}
}
