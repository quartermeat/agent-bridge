package main

// A minimal X11 client for XInput2 raw key events. It never grabs the keyboard.
// It is hand-written because github.com/jezek/xgb reads every event as 32 bytes,
// while XInput2 events are longer GenericEvents.

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

var x11le = binary.LittleEndian

const (
	x11ReplyError      = 0
	x11Reply           = 1
	x11MappingNotify   = 34
	x11GenericEvent    = 35
	x11QueryExtension  = 98
	x11GetKeyboardMap  = 101
	xiSelectEvents     = 46
	xiQueryVersion     = 47
	xiQueryDevice      = 48
	xiRawKeyPress      = 13
	xiRawKeyRelease    = 14
	xiAllMasterDevices = 1
	xiSlaveKeyboard    = 4
	x11SuperL          = 0xffeb
	x11SuperR          = 0xffec
	x11MaxPacket       = 1 << 20
)

var errX11Protocol = errors.New("invalid X11 protocol data")

func x11Pad(n int) int { return (n + 3) &^ 3 }

// x11Display returns the number of a local display such as ":0" or "unix:0.0".
func x11Display(display string) (string, error) {
	host, rest, ok := strings.Cut(display, ":")
	if !ok || host != "" && host != "unix" {
		return "", errors.New("a local X11 DISPLAY is required")
	}
	number, _, _ := strings.Cut(rest, ".")
	if _, err := strconv.ParseUint(number, 10, 16); err != nil {
		return "", errors.New("invalid X11 DISPLAY")
	}
	return number, nil
}

// x11Cookie picks the MIT-MAGIC-COOKIE-1 for a display from Xauthority data,
// preferring the entry for this host.
func x11Cookie(data []byte, host, number string) []byte {
	var fallback []byte
	for len(data) >= 2 {
		family := binary.BigEndian.Uint16(data)
		data = data[2:]
		var fields [4][]byte
		for i := range fields {
			if len(data) < 2 {
				return fallback
			}
			n := int(binary.BigEndian.Uint16(data))
			if len(data) < 2+n {
				return fallback
			}
			fields[i], data = data[2:2+n], data[2+n:]
		}
		if string(fields[2]) != "MIT-MAGIC-COOKIE-1" || len(fields[1]) != 0 && string(fields[1]) != number {
			continue
		}
		if family == 256 && string(fields[0]) == host {
			return fields[3]
		}
		if fallback == nil || family == 65535 {
			fallback = fields[3]
		}
	}
	return fallback
}

// x11Setup performs the connection handshake and returns the first root window
// and the keycode range.
func x11Setup(r io.Reader, w io.Writer, cookie []byte) (root uint32, minKey, maxKey byte, err error) {
	name := ""
	if len(cookie) > 0 {
		name = "MIT-MAGIC-COOKIE-1"
	}
	req := make([]byte, 12+x11Pad(len(name))+x11Pad(len(cookie)))
	req[0] = 'l'
	x11le.PutUint16(req[2:], 11)
	x11le.PutUint16(req[6:], uint16(len(name)))
	x11le.PutUint16(req[8:], uint16(len(cookie)))
	copy(req[12:], name)
	copy(req[12+x11Pad(len(name)):], cookie)
	if _, err = w.Write(req); err != nil {
		return
	}
	head := make([]byte, 8)
	if _, err = io.ReadFull(r, head); err != nil {
		return
	}
	body := make([]byte, 4*int(x11le.Uint16(head[6:])))
	if _, err = io.ReadFull(r, body); err != nil {
		return
	}
	if head[0] != 1 {
		err = errors.New("X11 connection refused")
		return
	}
	if len(body) < 32 {
		err = errX11Protocol
		return
	}
	offset := 32 + x11Pad(int(x11le.Uint16(body[16:]))) + 8*int(body[21])
	if body[20] == 0 || len(body) < offset+4 {
		err = errX11Protocol
		return
	}
	return x11le.Uint32(body[offset:]), body[26], body[27], nil
}

func x11ReadPacket(r io.Reader) ([]byte, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	if b[0] != x11Reply && b[0]&0x7f != x11GenericEvent {
		return b, nil
	}
	extra := 4 * uint64(x11le.Uint32(b[4:]))
	if extra > x11MaxPacket {
		return nil, errX11Protocol
	}
	b = append(b, make([]byte, extra)...)
	_, err := io.ReadFull(r, b[32:])
	return b, err
}

// x11Call sends a request and waits for its reply, skipping unrelated events.
func x11Call(r io.Reader, w io.Writer, req []byte) ([]byte, error) {
	if _, err := w.Write(req); err != nil {
		return nil, err
	}
	for {
		b, err := x11ReadPacket(r)
		if err != nil {
			return nil, err
		}
		switch b[0] {
		case x11ReplyError:
			return nil, errors.New("X11 request failed")
		case x11Reply:
			return b, nil
		}
	}
}

func x11Request(major, minor byte, size int) []byte {
	b := make([]byte, x11Pad(size))
	b[0], b[1] = major, minor
	x11le.PutUint16(b[2:], uint16(len(b)/4))
	return b
}

func x11KeymapRequest(minKey, maxKey byte) []byte {
	b := x11Request(x11GetKeyboardMap, 0, 8)
	b[4], b[5] = minKey, maxKey-minKey+1
	return b
}

func x11SuperKeys(reply []byte, minKey byte) map[uint32]bool {
	keys := map[uint32]bool{}
	perKey := int(reply[1])
	if perKey == 0 {
		return keys
	}
	for i := 0; 32+4*i+4 <= len(reply); i++ {
		if sym := x11le.Uint32(reply[32+4*i:]); sym == x11SuperL || sym == x11SuperR {
			keys[uint32(int(minKey)+i/perKey)] = true
		}
	}
	return keys
}

// x11XTestKeyboards returns the IDs of the virtual keyboards that XTEST (and so
// xdotool) injects through.
func x11XTestKeyboards(reply []byte) ([]uint16, error) {
	var ids []uint16
	offset := 32
	for range int(x11le.Uint16(reply[8:])) {
		if len(reply) < offset+12 {
			return nil, errX11Protocol
		}
		d := reply[offset:]
		id, use := x11le.Uint16(d), x11le.Uint16(d[2:])
		classes, nameLen := int(x11le.Uint16(d[6:])), int(x11le.Uint16(d[8:]))
		offset += 12
		if len(reply) < offset+x11Pad(nameLen) {
			return nil, errX11Protocol
		}
		if use == xiSlaveKeyboard && strings.Contains(string(reply[offset:offset+nameLen]), "XTEST") {
			ids = append(ids, id)
		}
		offset += x11Pad(nameLen)
		for range classes {
			if len(reply) < offset+4 {
				return nil, errX11Protocol
			}
			size := 4 * int(x11le.Uint16(reply[offset+2:]))
			if size < 4 || len(reply) < offset+size {
				return nil, errX11Protocol
			}
			offset += size
		}
	}
	return ids, nil
}

// x11RawKeys turns packets into detector events. Injected XTEST keys are dropped
// so that agent input can neither trigger the guard nor interrupt a double tap.
type x11RawKeys struct {
	opcode  byte
	supers  map[uint32]bool
	ignored []uint16
}

func (k *x11RawKeys) decode(b []byte) (inputGuardEvent, bool) {
	if len(b) < 32 || b[0]&0x7f != x11GenericEvent || b[1] != k.opcode {
		return inputGuardEvent{}, false
	}
	kind := x11le.Uint16(b[8:])
	if kind != xiRawKeyPress && kind != xiRawKeyRelease || slices.Contains(k.ignored, x11le.Uint16(b[20:])) {
		return inputGuardEvent{}, false
	}
	// Use the server timestamp so that a delayed read cannot change tap timing.
	return inputGuardEvent{at: time.UnixMilli(int64(x11le.Uint32(b[12:]))), super: k.supers[x11le.Uint32(b[16:])], pressed: kind == xiRawKeyPress}, true
}

// x11Watch reads keyboard state from an established connection until it fails.
func x11Watch(r io.Reader, w io.Writer, cookie []byte, ready func(), trigger func()) error {
	rootWindow, minKey, maxKey, err := x11Setup(r, w, cookie)
	if err != nil {
		return err
	}
	if maxKey < minKey {
		return errX11Protocol
	}
	const extension = "XInputExtension"
	query := x11Request(x11QueryExtension, 0, 8+len(extension))
	x11le.PutUint16(query[4:], uint16(len(extension)))
	copy(query[8:], extension)
	reply, err := x11Call(r, w, query)
	if err != nil {
		return err
	}
	if reply[8] == 0 {
		return errors.New("XInput extension unavailable")
	}
	keys := &x11RawKeys{opcode: reply[9]}
	// 2.2 delivers raw events even while another client holds a keyboard grab.
	version := x11Request(keys.opcode, xiQueryVersion, 8)
	x11le.PutUint16(version[4:], 2)
	x11le.PutUint16(version[6:], 2)
	if reply, err = x11Call(r, w, version); err != nil {
		return err
	}
	if major, minor := x11le.Uint16(reply[8:]), x11le.Uint16(reply[10:]); major < 2 || major == 2 && minor < 1 {
		return errors.New("XInput 2.1 or newer is required")
	}
	if reply, err = x11Call(r, w, x11Request(keys.opcode, xiQueryDevice, 8)); err != nil {
		return err
	}
	if keys.ignored, err = x11XTestKeyboards(reply); err != nil {
		return err
	}
	selection := x11Request(keys.opcode, xiSelectEvents, 20)
	x11le.PutUint32(selection[4:], rootWindow)
	x11le.PutUint16(selection[8:], 1)
	x11le.PutUint16(selection[12:], xiAllMasterDevices)
	x11le.PutUint16(selection[14:], 1)
	x11le.PutUint32(selection[16:], 1<<xiRawKeyPress|1<<xiRawKeyRelease)
	if _, err = w.Write(selection); err != nil {
		return err
	}
	// This round trip also reports an error from the selection above.
	if reply, err = x11Call(r, w, x11KeymapRequest(minKey, maxKey)); err != nil {
		return err
	}
	if keys.supers = x11SuperKeys(reply, minKey); len(keys.supers) == 0 {
		return errors.New("no Super key in the keyboard mapping")
	}
	ready()
	var detector inputTapDetector
	for {
		b, err := x11ReadPacket(r)
		if err != nil {
			return err
		}
		switch b[0] & 0x7f {
		case x11ReplyError:
			return errors.New("X11 request failed")
		case x11Reply: // the only later request is a keyboard mapping refresh
			keys.supers = x11SuperKeys(b, minKey)
		case x11MappingNotify:
			if b[4] == 1 {
				if _, err := w.Write(x11KeymapRequest(minKey, maxKey)); err != nil {
					return err
				}
			}
		default:
			if event, ok := keys.decode(b); ok && detector.event(event) {
				trigger()
			}
		}
	}
}

func watchDoubleSuper(ctx context.Context, trigger func()) error {
	number, err := x11Display(os.Getenv("DISPLAY"))
	if err != nil {
		return err
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", "/tmp/.X11-unix/X"+number)
	if err != nil {
		return errors.New("X11 connection failed")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	path := os.Getenv("XAUTHORITY")
	if path == "" {
		if home, err := os.UserHomeDir(); err == nil {
			path = home + "/.Xauthority"
		}
	}
	authority, _ := os.ReadFile(path) // the server may allow this user without a cookie
	host, _ := os.Hostname()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	err = x11Watch(bufio.NewReader(conn), conn, x11Cookie(authority, host, number), func() {
		_ = conn.SetDeadline(time.Time{})
		log.Print("input guard watching")
	}, trigger)
	if ctx.Err() != nil {
		return nil
	}
	return err
}
