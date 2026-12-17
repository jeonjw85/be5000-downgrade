package tftp

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	opRRQ   = 1
	opWRQ   = 2
	opDATA  = 3
	opACK   = 4
	opERROR = 5
	opOACK  = 6
)

type optPair struct {
	name  string
	value string
}

func parseRRQ(data []byte) (filename, mode string, opts []optPair, err error) {
	if len(data) < 4 || binary.BigEndian.Uint16(data[:2]) != opRRQ {
		return "", "", nil, errors.New("not an RRQ packet")
	}
	rest := data[2:]
	nextField := func() (string, bool) {
		for i, b := range rest {
			if b == 0 {
				v := string(rest[:i])
				rest = rest[i+1:]
				return v, true
			}
		}
		return "", false
	}
	var ok bool
	if filename, ok = nextField(); !ok {
		return "", "", nil, errors.New("missing filename")
	}
	if mode, ok = nextField(); !ok {
		return "", "", nil, errors.New("missing mode")
	}
	for len(rest) > 0 {
		key, ok := nextField()
		if !ok {
			return "", "", nil, errors.New("unterminated option name")
		}
		if key == "" {
			break
		}
		val, ok := nextField()
		if !ok {
			return "", "", nil, errors.New("unterminated option value")
		}
		opts = append(opts, optPair{name: key, value: val})
	}
	return filename, mode, opts, nil
}

func encodeOACK(opts []optPair) []byte {
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, opOACK)
	for _, o := range opts {
		b = append(b, o.name...)
		b = append(b, 0)
		b = append(b, o.value...)
		b = append(b, 0)
	}
	return b
}

func encodeData(block uint16, data []byte) []byte {
	b := make([]byte, 4+len(data))
	binary.BigEndian.PutUint16(b[0:2], opDATA)
	binary.BigEndian.PutUint16(b[2:4], block)
	copy(b[4:], data)
	return b
}

func encodeError(code uint16, msg string) []byte {
	b := make([]byte, 4+len(msg)+1)
	binary.BigEndian.PutUint16(b[0:2], opERROR)
	binary.BigEndian.PutUint16(b[2:4], code)
	copy(b[4:], msg)
	return b
}

func parseACK(data []byte) (uint16, error) {
	if len(data) < 4 || binary.BigEndian.Uint16(data[:2]) != opACK {
		return 0, fmt.Errorf("not an ACK")
	}
	return binary.BigEndian.Uint16(data[2:4]), nil
}

func parseError(data []byte) error {
	code := uint16(0)
	if len(data) >= 4 {
		code = binary.BigEndian.Uint16(data[2:4])
	}
	msg := ""
	if len(data) > 4 {
		msg = string(data[4:])
	}
	return fmt.Errorf("client error %d: %s", code, msg)
}
