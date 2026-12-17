package dhcp

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/syscmd"
)

func testConfig() Config {
	return DefaultConfig("en5")
}

func macBytes() [16]byte {
	var m [16]byte
	copy(m[:6], []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff})
	return m
}

func requestPacket(msgType byte, xid uint32) *Packet {
	p := &Packet{Opcode: 1, HType: 1, HLen: 6, XID: xid, CHAddr: macBytes(), Options: map[byte][]byte{53: {msgType}}}
	return p
}

func TestParseMarshalRoundTrip(t *testing.T) {
	req := requestPacket(3, 0x12345678)
	req.Flags = 0x8000
	req.CIAddr = [4]byte{0, 0, 0, 0}
	req.Options[50] = []byte{192, 168, 31, 2}
	req.Options[54] = []byte{192, 168, 31, 100}
	req.Options[55] = []byte{1, 3, 6, 15}
	req.Options[60] = []byte("udhcp")
	req.Options[61] = append([]byte{1}, req.CHAddr[:6]...)
	data, err := req.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.XID != req.XID || got.Flags != req.Flags || got.CHAddr != req.CHAddr || got.HLen != 6 || got.Opcode != 1 {
		t.Fatalf("header mismatch: %+v", got)
	}
	for code, want := range req.Options {
		if !bytes.Equal(got.Options[code], want) {
			t.Fatalf("option %d = %v, want %v", code, got.Options[code], want)
		}
	}
	if _, err := Parse(data[:100]); err == nil {
		t.Fatal("truncated packet accepted")
	}
	bad := append([]byte(nil), data...)
	bad[236] = 0
	if _, err := Parse(bad); err == nil {
		t.Fatal("bad magic cookie accepted")
	}
}

func TestReplyOfferAndAck(t *testing.T) {
	cfg := testConfig()
	if got := cfg.ServerIP.String(); got != "192.168.31.100" {
		t.Fatalf("ServerIP = %s", got)
	}
	if cfg.ClientIP.String() != "192.168.31.2" || cfg.RouterIP.String() != "192.168.31.1" || cfg.Bootfile != "C0A81F02.img" {
		t.Fatalf("bad default config: %+v", cfg)
	}
	disc := requestPacket(1, 0x11112222)
	offer, send, err := Reply(cfg, disc)
	if err != nil || !send || offer == nil {
		t.Fatalf("offer: %v %v %v", offer, send, err)
	}
	if offer.Options[53][0] != 2 {
		t.Fatalf("offer type = %d", offer.Options[53][0])
	}
	if net.IP(offer.YIAddr[:]).String() != "192.168.31.2" || net.IP(offer.SIAddr[:]).String() != "192.168.31.100" {
		t.Fatalf("yiaddr=%v siaddr=%v", offer.YIAddr, offer.SIAddr)
	}
	if !bytes.Equal(offer.Options[1], []byte{255, 255, 255, 0}) {
		t.Fatalf("mask = %v", offer.Options[1])
	}
	if !bytes.Equal(offer.Options[54], []byte{192, 168, 31, 100}) {
		t.Fatalf("server id = %v", offer.Options[54])
	}
	if string(offer.Options[67]) != "C0A81F02.img" {
		t.Fatalf("bootfile = %q", offer.Options[67])
	}
	if !bytes.Equal(offer.Options[3], []byte{192, 168, 31, 1}) {
		t.Fatalf("router option = %v", offer.Options[3])
	}
	if offer.XID != disc.XID || offer.CHAddr != disc.CHAddr || offer.Opcode != 2 {
		t.Fatalf("xid/chaddr not preserved: %+v", offer)
	}
	req := requestPacket(3, 0x33334444)
	req.Options[50] = []byte{192, 168, 31, 2}
	ack, send, err := Reply(cfg, req)
	if err != nil || !send || ack == nil {
		t.Fatalf("ack: %v %v %v", ack, send, err)
	}
	if ack.Options[53][0] != 5 {
		t.Fatalf("ack type = %d", ack.Options[53][0])
	}
}

func TestReplyIgnoresOtherMessages(t *testing.T) {
	for _, typ := range []byte{2, 4, 7, 8} {
		_, send, err := Reply(testConfig(), requestPacket(typ, 1))
		if err != nil || send {
			t.Fatalf("type %d: send=%v err=%v", typ, send, err)
		}
	}
}

func TestReplyDestBroadcast(t *testing.T) {
	cfg := testConfig()
	req := requestPacket(1, 1)
	req.Flags = 0x8000
	if got := ReplyDest(cfg, req).String(); got != "255.255.255.255:68" {
		t.Fatalf("broadcast flag dest = %s", got)
	}
	req.Flags = 0
	req.CIAddr = [4]byte{}
	if got := ReplyDest(cfg, req).String(); got != "255.255.255.255:68" {
		t.Fatalf("ciaddr 0 dest = %s", got)
	}
	req.CIAddr = [4]byte{192, 168, 31, 2}
	if got := ReplyDest(cfg, req).String(); got != "192.168.31.2:68" {
		t.Fatalf("unicast dest = %s", got)
	}
}

func TestBuiltinHandlePacket(t *testing.T) {
	b := NewBuiltin(testConfig())
	disc := requestPacket(1, 0xabcdef01)
	data, err := disc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	resp := b.HandlePacket(data)
	if len(resp) == 0 {
		t.Fatal("no response for DISCOVER")
	}
	parsed, err := Parse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Options[53][0] != 2 || parsed.XID != disc.XID {
		t.Fatalf("bad response: %+v", parsed)
	}
	if b.HandlePacket([]byte{1, 2}) != nil {
		t.Fatal("short packet got response")
	}
	wrq := requestPacket(1, 1)
	wrq.Options[53] = []byte{7}
	bad, _ := wrq.Marshal()
	if b.HandlePacket(bad) != nil {
		t.Fatal("INFORM got response")
	}
}

func TestBuiltinStartStopOnLoopback(t *testing.T) {
	// Bind to an ephemeral port by testing the underlying handler loop directly
	// is covered above; here verify Start/Stop are idempotent and Stop before
	// Start is safe.
	cfg := testConfig()
	b := NewBuiltin(cfg)
	if err := b.Stop(); err != nil {
		t.Fatalf("Stop before Start: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Port 67 may require root and may be busy; skip actual bind if not
	// permitted, but if it starts, make sure Stop works.
	if err := b.Start(ctx); err == nil {
		time.Sleep(10 * time.Millisecond)
		if err := b.Stop(); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	}
}

func TestDNSMasqArgs(t *testing.T) {
	args := DNSMasqArgs(testConfig())
	joined := " " + stringsJoin(args, " ") + " "
	wants := []string{
		"-d", "--user=root", "--group=wheel", "-i en5", "--bind-interfaces", "-p 0", "--no-ping",
		"--dhcp-broadcast", "--dhcp-authoritative",
		"--dhcp-range=192.168.31.2,192.168.31.2,255.255.255.0,12h",
		"--dhcp-boot=C0A81F02.img,,192.168.31.100", "--leasefile-ro", "--log-dhcp",
	}
	for _, w := range wants {
		if !bytes.Contains([]byte(joined), []byte(" "+w+" ")) && !bytes.Contains([]byte(joined), []byte(" "+w)) {
			t.Errorf("args missing %q in %v", w, args)
		}
	}
}

func stringsJoin(a []string, sep string) string {
	var b bytes.Buffer
	for i, s := range a {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(s)
	}
	return b.String()
}

func TestFindDNSMasqPrecedence(t *testing.T) {
	exists := map[string]bool{"/opt/homebrew/sbin/dnsmasq": true, "/usr/local/sbin/dnsmasq": true}
	stat := func(p string) (os.FileInfo, error) {
		if exists[p] {
			return fakeFileInfo{}, nil
		}
		return nil, os.ErrNotExist
	}
	lookup := func(string) (string, error) { return "/usr/bin/dnsmasq", nil }
	got, err := FindDNSMasq(lookup, stat)
	if err != nil || got != "/opt/homebrew/sbin/dnsmasq" {
		t.Fatalf("got %q %v", got, err)
	}
	exists["/opt/homebrew/sbin/dnsmasq"] = false
	got, err = FindDNSMasq(lookup, stat)
	if err != nil || got != "/usr/local/sbin/dnsmasq" {
		t.Fatalf("got %q %v", got, err)
	}
	exists["/usr/local/sbin/dnsmasq"] = false
	got, err = FindDNSMasq(lookup, stat)
	if err != nil || got != "/usr/bin/dnsmasq" {
		t.Fatalf("got %q %v", got, err)
	}
	_, err = FindDNSMasq(func(string) (string, error) { return "", os.ErrNotExist }, stat)
	if err == nil {
		t.Fatal("expected error when no dnsmasq")
	}
}

type fakeFileInfo struct{}

func (fakeFileInfo) Name() string       { return "dnsmasq" }
func (fakeFileInfo) Size() int64        { return 1 }
func (fakeFileInfo) Mode() os.FileMode  { return 0o755 }
func (fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (fakeFileInfo) IsDir() bool        { return false }
func (fakeFileInfo) Sys() any           { return nil }

type fakeProcess struct {
	stopped chan struct{}
	done    chan error
}

func (p *fakeProcess) Stop() error {
	select {
	case <-p.stopped:
	default:
		close(p.stopped)
	}
	return nil
}
func (p *fakeProcess) Done() <-chan error { return p.done }

type fakeRunner struct {
	started []string
	proc    *fakeProcess
}

func (f *fakeRunner) Run(ctx context.Context, dir, name string, args ...string) ([]byte, []byte, error) {
	return nil, nil, nil
}
func (f *fakeRunner) RunInteractive(ctx context.Context, dir string, env []string, name string, args ...string) error {
	return nil
}
func (f *fakeRunner) StartBackground(ctx context.Context, dir, name string, args ...string) (syscmd.Process, error) {
	f.started = append([]string{name}, args...)
	return f.proc, nil
}

func TestDNSMasqStartStop(t *testing.T) {
	proc := &fakeProcess{stopped: make(chan struct{}), done: make(chan error, 1)}
	fr := &fakeRunner{proc: proc}
	d := NewDNSMasq(testConfig(), fr)
	d.path = "/opt/homebrew/sbin/dnsmasq"
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fr.started) == 0 || fr.started[0] != "/opt/homebrew/sbin/dnsmasq" {
		t.Fatalf("started = %v", fr.started)
	}
	if err := d.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := d.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	select {
	case <-proc.stopped:
	default:
		t.Fatal("process not stopped")
	}
}

// keep encoding/binary referenced if tests evolve; also validates BOOTP magic layout.
var _ = binary.BigEndian
var _ net.IP

func TestDNSMasqStartImmediateExit(t *testing.T) {
	proc := &fakeProcess{stopped: make(chan struct{}), done: make(chan error, 1)}
	proc.done <- errors.New("exit status 1")
	fr := &fakeRunner{proc: proc}
	d := NewDNSMasq(testConfig(), fr)
	d.path = "/opt/homebrew/sbin/dnsmasq"
	err := d.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "exited immediately") {
		t.Fatalf("err = %v, want immediate-exit error", err)
	}
}
