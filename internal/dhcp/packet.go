package dhcp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sort"
)

const (
	dhcpDiscover = 1
	dhcpOffer    = 2
	dhcpRequest  = 3
	dhcpAck      = 5
	dhcpNAK      = 6

	optSubnetMask  = 1
	optRouter      = 3
	optRequestedIP = 50
	optMessageType = 53
	optServerID    = 54
	optBootfile    = 67
	optEnd         = 255
)

var magicCookie = []byte{99, 130, 83, 99}

type Config struct {
	Iface    string
	ServerIP net.IP
	RouterIP net.IP
	ClientIP net.IP
	Bootfile string
}

func DefaultConfig(iface string) Config {
	return Config{
		Iface:    iface,
		ServerIP: net.IPv4(192, 168, 31, 100).To4(),
		RouterIP: net.IPv4(192, 168, 31, 1).To4(),
		ClientIP: net.IPv4(192, 168, 31, 2).To4(),
		Bootfile: "C0A81F02.img",
	}
}

type Packet struct {
	Opcode  byte
	HType   byte
	HLen    byte
	Hops    byte
	XID     uint32
	Secs    uint16
	Flags   uint16
	CIAddr  [4]byte
	YIAddr  [4]byte
	SIAddr  [4]byte
	GIAddr  [4]byte
	CHAddr  [16]byte
	Options map[byte][]byte
}

func Parse(data []byte) (*Packet, error) {
	if len(data) < 240 {
		return nil, errors.New("dhcp: packet too short")
	}
	if !equalBytes(data[236:240], magicCookie) {
		return nil, errors.New("dhcp: bad magic cookie")
	}
	p := &Packet{
		Opcode:  data[0],
		HType:   data[1],
		HLen:    data[2],
		Hops:    data[3],
		XID:     binary.BigEndian.Uint32(data[4:8]),
		Secs:    binary.BigEndian.Uint16(data[8:10]),
		Flags:   binary.BigEndian.Uint16(data[10:12]),
		Options: make(map[byte][]byte),
	}
	copy(p.CIAddr[:], data[12:16])
	copy(p.YIAddr[:], data[16:20])
	copy(p.SIAddr[:], data[20:24])
	copy(p.GIAddr[:], data[24:28])
	copy(p.CHAddr[:], data[28:44])
	i := 240
	for i < len(data) {
		code := data[i]
		i++
		if code == 0 {
			continue
		}
		if code == optEnd {
			break
		}
		if i >= len(data) {
			return nil, errors.New("dhcp: truncated option length")
		}
		n := int(data[i])
		i++
		if i+n > len(data) {
			return nil, errors.New("dhcp: truncated option value")
		}
		p.Options[code] = append([]byte(nil), data[i:i+n]...)
		i += n
	}
	return p, nil
}

func (p *Packet) Marshal() ([]byte, error) {
	b := make([]byte, 240)
	b[0] = p.Opcode
	b[1] = p.HType
	b[2] = p.HLen
	b[3] = p.Hops
	binary.BigEndian.PutUint32(b[4:8], p.XID)
	binary.BigEndian.PutUint16(b[8:10], p.Secs)
	binary.BigEndian.PutUint16(b[10:12], p.Flags)
	copy(b[12:16], p.CIAddr[:])
	copy(b[16:20], p.YIAddr[:])
	copy(b[20:24], p.SIAddr[:])
	copy(b[24:28], p.GIAddr[:])
	copy(b[28:44], p.CHAddr[:])
	copy(b[236:240], magicCookie)
	codes := make([]int, 0, len(p.Options))
	for c := range p.Options {
		codes = append(codes, int(c))
	}
	sort.Ints(codes)
	for _, c := range codes {
		if c == 0 || c == int(optEnd) {
			continue
		}
		val := p.Options[byte(c)]
		if len(val) > 255 {
			return nil, fmt.Errorf("dhcp: option %d too long", c)
		}
		b = append(b, byte(c), byte(len(val)))
		b = append(b, val...)
	}
	b = append(b, optEnd)
	for len(b) < 300 {
		b = append(b, 0)
	}
	return b, nil
}

func Reply(cfg Config, req *Packet) (*Packet, bool, error) {
	if req == nil {
		return nil, false, errors.New("dhcp: nil request")
	}
	msgType := byte(0)
	if v := req.Options[optMessageType]; len(v) > 0 {
		msgType = v[0]
	}
	var replyType byte
	switch msgType {
	case dhcpDiscover:
		replyType = dhcpOffer
	case dhcpRequest:
		if reqIP := req.Options[optRequestedIP]; len(reqIP) == 4 && !equalBytes(reqIP, cfg.ClientIP.To4()) {
			// Requested a different address; NAK so the client restarts discovery.
			replyType = dhcpNAK
		} else {
			replyType = dhcpAck
		}
	default:
		return nil, false, nil
	}
	server := cfg.ServerIP.To4()
	client := cfg.ClientIP.To4()
	if server == nil || client == nil {
		return nil, false, errors.New("dhcp: invalid configuration")
	}
	r := &Packet{
		Opcode:  2,
		HType:   req.HType,
		HLen:    req.HLen,
		Hops:    0,
		XID:     req.XID,
		Secs:    0,
		Flags:   req.Flags,
		CHAddr:  req.CHAddr,
		Options: map[byte][]byte{},
	}
	if r.HType == 0 {
		r.HType = 1
	}
	if r.HLen == 0 {
		r.HLen = 6
	}
	if replyType != dhcpNAK {
		copy(r.YIAddr[:], client)
		copy(r.SIAddr[:], server)
		r.Options[optBootfile] = []byte(cfg.Bootfile)
		if router := cfg.RouterIP.To4(); router != nil {
			r.Options[optRouter] = append([]byte(nil), router...)
		}
	}
	r.Options[optMessageType] = []byte{replyType}
	r.Options[optSubnetMask] = []byte{255, 255, 255, 0}
	r.Options[optServerID] = append([]byte(nil), server...)
	return r, true, nil
}

func ReplyDest(cfg Config, req *Packet) *net.UDPAddr {
	if req.Flags&0x8000 != 0 || req.CIAddr == [4]byte{} {
		return &net.UDPAddr{IP: net.IPv4bcast, Port: 68}
	}
	ip := net.IP(append([]byte(nil), req.CIAddr[:]...))
	return &net.UDPAddr{IP: ip, Port: 68}
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
