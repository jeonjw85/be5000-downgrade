package dhcp

import (
	"context"
	"errors"
	"net"
	"sync"
)

type Server interface {
	Start(ctx context.Context) error
	Stop() error
}

type Builtin struct {
	cfg    Config
	conn   net.PacketConn
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	closed bool
}

func NewBuiltin(cfg Config) *Builtin {
	return &Builtin{cfg: cfg}
}

func (b *Builtin) HandlePacket(data []byte) []byte {
	req, err := Parse(data)
	if err != nil {
		return nil
	}
	reply, send, err := Reply(b.cfg, req)
	if err != nil || !send {
		return nil
	}
	out, err := reply.Marshal()
	if err != nil {
		return nil
	}
	return out
}

func (b *Builtin) Start(ctx context.Context) error {
	b.mu.Lock()
	if b.conn != nil {
		b.mu.Unlock()
		return errors.New("dhcp: already started")
	}
	lc := net.ListenConfig{Control: interfaceControl(b.cfg.Iface)}
	conn, err := lc.ListenPacket(ctx, "udp4", ":67")
	if err != nil {
		b.mu.Unlock()
		return err
	}
	b.conn = conn
	runCtx, cancel := context.WithCancel(ctx)
	b.cancel = cancel
	b.done = make(chan struct{})
	done := b.done
	b.mu.Unlock()

	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for {
			select {
			case <-runCtx.Done():
				return
			default:
			}
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				if runCtx.Err() != nil {
					return
				}
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					continue
				}
				return
			}
			pkt := append([]byte(nil), buf[:n]...)
			req, err := Parse(pkt)
			if err != nil {
				continue
			}
			reply, send, err := Reply(b.cfg, req)
			if err != nil || !send {
				continue
			}
			out, err := reply.Marshal()
			if err != nil {
				continue
			}
			dest := ReplyDest(b.cfg, req)
			if addr != nil && req.Flags&0x8000 == 0 && req.CIAddr == [4]byte{} {
				// During initial discovery the client has no IP yet; broadcast.
				dest = &net.UDPAddr{IP: net.IPv4bcast, Port: 68}
			}
			_, _ = conn.WriteTo(out, dest)
		}
	}()
	return nil
}

func (b *Builtin) Stop() error {
	b.mu.Lock()
	if b.conn == nil {
		b.mu.Unlock()
		return nil
	}
	conn := b.conn
	cancel := b.cancel
	done := b.done
	b.conn = nil
	b.cancel = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	_ = conn.Close()
	if done != nil {
		<-done
	}
	return nil
}
