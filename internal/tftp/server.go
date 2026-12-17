package tftp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

type EventKind string

const (
	EventStarted  EventKind = "started"
	EventProgress EventKind = "progress"
	EventDone     EventKind = "done"
	EventFailed   EventKind = "failed"
)

type Event struct {
	Kind     EventKind
	Stage    int
	Remote   *net.UDPAddr
	Filename string
	Sent     int64
	Total    int64
	Rate     float64
	Err      error
}

type Source struct {
	Stage int
	Path  string
}

type Config struct {
	Addr     string
	ServerIP string
	Retries  int
	Timeout  time.Duration
	Provider func() Source
	Events   chan<- Event
}

type Server struct {
	cfg      Config
	conn     *net.UDPConn
	closeMu  sync.Mutex
	closed   bool
	sessMu   sync.Mutex
	sessions map[*net.UDPConn]struct{}
}

func New(cfg Config) *Server {
	if cfg.Addr == "" {
		cfg.Addr = "0.0.0.0:69"
	}
	if cfg.Retries <= 0 {
		cfg.Retries = 15
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 2500 * time.Millisecond
	}
	if cfg.Provider == nil {
		cfg.Provider = func() Source { return Source{} }
	}
	return &Server{cfg: cfg, sessions: make(map[*net.UDPConn]struct{})}
}

func (s *Server) Listen() error {
	addr, err := net.ResolveUDPAddr("udp4", s.cfg.Addr)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp4", addr)
	if err != nil {
		return err
	}
	s.conn = conn
	return nil
}

func (s *Server) LocalAddr() net.Addr {
	if s.conn == nil {
		return nil
	}
	return s.conn.LocalAddr()
}

func (s *Server) Close() error {
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.sessMu.Lock()
	for c := range s.sessions {
		_ = c.Close()
	}
	s.sessMu.Unlock()
	return nil
}

func (s *Server) isClosed() bool {
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	return s.closed
}

func (s *Server) Serve(ctx context.Context) error {
	if s.conn == nil {
		return errors.New("tftp: Listen must be called before Serve")
	}
	conn := s.conn
	stopWatcher := make(chan struct{})
	defer close(stopWatcher)
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-stopWatcher:
		}
	}()
	var wg sync.WaitGroup
	defer wg.Wait()
	buf := make([]byte, 2048)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil || s.isClosed() {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		pkt := append([]byte(nil), buf[:n]...)
		if len(pkt) < 2 {
			continue
		}
		op := binary.BigEndian.Uint16(pkt[:2])
		switch op {
		case opWRQ:
			_, _ = conn.WriteToUDP(encodeError(2, "write not allowed"), addr)
		case opRRQ:
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.handleRRQ(ctx, conn, addr, pkt)
			}()
		}
	}
}

func (s *Server) emit(ctx context.Context, ev Event) {
	if s.cfg.Events == nil {
		return
	}
	if ev.Kind == EventProgress {
		// Progress is advisory; drop it instead of blocking a transfer when
		// the consumer is busy (for example during a countdown).
		select {
		case s.cfg.Events <- ev:
		default:
		}
		return
	}
	select {
	case s.cfg.Events <- ev:
	case <-ctx.Done():
	}
}

func (s *Server) registerSession(c *net.UDPConn) {
	s.sessMu.Lock()
	s.sessions[c] = struct{}{}
	s.sessMu.Unlock()
}

func (s *Server) unregisterSession(c *net.UDPConn) {
	s.sessMu.Lock()
	delete(s.sessions, c)
	s.sessMu.Unlock()
}

func (s *Server) handleRRQ(ctx context.Context, listener *net.UDPConn, addr *net.UDPAddr, req []byte) {
	filename, _, opts, err := parseRRQ(req)
	if err != nil {
		_, _ = listener.WriteToUDP(encodeError(4, "bad request"), addr)
		return
	}
	src := s.cfg.Provider()
	f, err := os.Open(src.Path)
	if err != nil {
		_, _ = listener.WriteToUDP(encodeError(0, "file unavailable"), addr)
		s.emit(ctx, Event{Kind: EventFailed, Stage: src.Stage, Remote: addr, Filename: filename, Err: err})
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.emit(ctx, Event{Kind: EventFailed, Stage: src.Stage, Remote: addr, Filename: filename, Err: err})
		return
	}
	total := info.Size()

	blksize := 512
	timeout := s.cfg.Timeout
	var accepted []optPair
	seen := map[string]bool{}
	for _, o := range opts {
		switch o.name {
		case "blksize":
			v, err := strconv.Atoi(o.value)
			if err == nil && v >= 8 && v <= 65464 {
				blksize = v
			} else if len(accepted) > 0 || seen["blksize"] {
				continue
			} else {
				continue
			}
			if !seen[o.name] {
				accepted = append(accepted, optPair{"blksize", strconv.Itoa(blksize)})
				seen[o.name] = true
			} else {
				for i := range accepted {
					if accepted[i].name == "blksize" {
						accepted[i].value = strconv.Itoa(blksize)
					}
				}
			}
		case "timeout":
			v, err := strconv.Atoi(o.value)
			if err == nil && v >= 1 && v <= 255 {
				timeout = time.Duration(v) * time.Second
				if !seen[o.name] {
					accepted = append(accepted, optPair{"timeout", strconv.Itoa(v)})
					seen[o.name] = true
				} else {
					for i := range accepted {
						if accepted[i].name == "timeout" {
							accepted[i].value = strconv.Itoa(v)
						}
					}
				}
			}
		case "tsize":
			if !seen[o.name] {
				accepted = append(accepted, optPair{"tsize", strconv.FormatInt(total, 10)})
				seen[o.name] = true
			}
		}
	}

	localIP := net.IPv4zero
	if s.cfg.ServerIP != "" {
		if ip := net.ParseIP(s.cfg.ServerIP); ip != nil {
			localIP = ip
		}
	}
	sess, err := net.ListenUDP("udp4", &net.UDPAddr{IP: localIP, Port: 0})
	if err != nil {
		s.emit(ctx, Event{Kind: EventFailed, Stage: src.Stage, Remote: addr, Filename: filename, Err: err})
		return
	}
	s.registerSession(sess)
	defer func() {
		s.unregisterSession(sess)
		_ = sess.Close()
	}()

	done := func(ev Event) {
		ev.Stage = src.Stage
		ev.Remote = addr
		ev.Filename = filename
		s.emit(ctx, ev)
	}
	done(Event{Kind: EventStarted, Total: total})

	if len(accepted) > 0 {
		if ok, err := s.sendAndWait(ctx, sess, addr, encodeOACK(accepted), 0, timeout); !ok {
			done(Event{Kind: EventFailed, Err: fmt.Errorf("OACK: %w", err)})
			return
		}
	}

	buf := make([]byte, blksize)
	var sent int64
	var block uint16 = 1
	start := time.Now()
	lastProgress := start
	for {
		n, rerr := f.Read(buf)
		if rerr != nil && rerr != io.EOF {
			done(Event{Kind: EventFailed, Sent: sent, Total: total, Err: rerr})
			return
		}
		if ok, err := s.sendAndWait(ctx, sess, addr, encodeData(block, buf[:n]), block, timeout); !ok {
			done(Event{Kind: EventFailed, Sent: sent, Total: total, Err: err})
			return
		}
		sent += int64(n)
		now := time.Now()
		final := n < blksize
		if final || now.Sub(lastProgress) >= 200*time.Millisecond {
			elapsed := now.Sub(start).Seconds()
			if elapsed <= 0 {
				elapsed = 0.001
			}
			lastProgress = now
			done(Event{Kind: EventProgress, Sent: sent, Total: total, Rate: float64(sent) / elapsed / (1024 * 1024)})
		}
		if final {
			break
		}
		block++
	}
	done(Event{Kind: EventDone, Sent: sent, Total: total})
}

func (s *Server) sendAndWait(ctx context.Context, sess *net.UDPConn, addr *net.UDPAddr, pkt []byte, block uint16, timeout time.Duration) (bool, error) {
	var lastErr error
	for attempt := 0; attempt <= s.cfg.Retries; attempt++ {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if _, err := sess.WriteToUDP(pkt, addr); err != nil {
			return false, err
		}
		ok, err := waitForAck(ctx, sess, addr, block, timeout)
		if ok {
			return true, nil
		}
		lastErr = err
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
		}
		if err != nil && !errors.Is(err, errTimeout) {
			return false, err
		}
	}
	if lastErr == nil {
		lastErr = errTimeout
	}
	return false, lastErr
}

var errTimeout = errors.New("timeout waiting for ACK")

func waitForAck(ctx context.Context, sess *net.UDPConn, clientAddr *net.UDPAddr, block uint16, timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 516)
	for {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false, errTimeout
		}
		wait := remaining
		if wait > 200*time.Millisecond {
			wait = 200 * time.Millisecond
		}
		_ = sess.SetReadDeadline(time.Now().Add(wait))
		n, from, err := sess.ReadFromUDP(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return false, err
		}
		if !from.IP.Equal(clientAddr.IP) || from.Port != clientAddr.Port {
			continue
		}
		if n < 2 {
			continue
		}
		switch binary.BigEndian.Uint16(buf[:2]) {
		case opERROR:
			return false, parseError(buf[:n])
		case opACK:
			got, err := parseACK(buf[:n])
			if err == nil && got == block {
				return true, nil
			}
		}
	}
}
