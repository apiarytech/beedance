/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package sil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// DefaultBaud is a serial rig's speed unless its address gives one. A USB
// CDC port (a Raspberry Pi Pico's) ignores it.
const DefaultBaud = 115200

// OpenRig connects to a rig at addr:
//
//	tcp://host:port or host:port     over TCP
//	serial:/dev/ttyACM0              a serial port, 8N1 at DefaultBaud
//	serial:COM3?baud=9600            on Windows, at 9600 baud
//	serial:COM3?baud=115200&dtr=off  with the DTR line off
//
// dtr and rts (on or off) set the port's two control lines. Many ESP32
// boards wire them to the chip's BOOT pin (GPIO0) and its reset: such a
// board wants both off, or it reads its button pressed, or it stays in
// reset. A USB CDC device (a Raspberry Pi Pico's) sends only with one on.
// Left out, a line is as the system leaves it, except on Windows: DTR on
// and RTS off there.
//
// What a serial port holds as it is opened is dropped (settle).
func OpenRig(ctx context.Context, addr string) (*Rig, error) {
	rest, ok := strings.CutPrefix(addr, "serial:")
	if !ok {
		return DialRig(ctx, addr)
	}
	path, baud, l, err := parseSerial(rest)
	if err != nil {
		return nil, fmt.Errorf("rig %s: %w", addr, err)
	}
	port, err := openSerial(path, baud, l)
	if err != nil {
		return nil, fmt.Errorf("rig %s: %w", addr, err)
	}
	return NewRig(port), nil
}

// lines are a serial port's control lines as an address asks for them:
// nil leaves a line as the system has it.
type lines struct {
	dtr, rts *bool
}

// parseSerial reads what follows serial: in a rig's address.
func parseSerial(rest string) (path string, baud int, l lines, err error) {
	path = strings.TrimPrefix(rest, "//")
	baud = DefaultBaud
	p, q, found := strings.Cut(path, "?")
	path = p
	if path == "" {
		return "", 0, l, errors.New("no serial port")
	}
	if !found {
		return path, baud, l, nil
	}
	for _, kv := range strings.Split(q, "&") {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "baud":
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return "", 0, l, fmt.Errorf("baud %q: want a number of bits a second", v)
			}
			baud = n
		case "dtr", "rts":
			var on bool
			switch v {
			case "on":
				on = true
			case "off":
			default:
				return "", 0, l, fmt.Errorf("%s %q: want on or off", k, v)
			}
			if k == "dtr" {
				l.dtr = &on
			} else {
				l.rts = &on
			}
		default:
			return "", 0, l, fmt.Errorf("%q: want serial:PATH?baud=N&dtr=on|off&rts=on|off", kv)
		}
	}
	return path, baud, l, nil
}

// settleQuiet is how long a port just opened must say nothing, and
// settleMax how long to wait for that.
const (
	settleQuiet = 100 * time.Millisecond
	settleMax   = 2 * time.Second
)

// settle reads away what a port holds as it is opened: what the board said
// with no one connected, such as the boot messages an ESP32-S3 prints on
// its own USB port at a reset, or the rest of a reply whose reader left.
// Taken for a reply, a line of it would put every later reply one request
// late. read returns what there is, or nothing (io.EOF too) after a short
// wait. A port that is never quiet is left to the requests.
func settle(read func([]byte) (int, error), quiet, most time.Duration) error {
	b := make([]byte, 512)
	start := time.Now()
	for last := start; time.Since(last) < quiet && time.Since(start) < most; {
		n, err := read(b)
		switch {
		case n > 0:
			last = time.Now()
		case err != nil && err != io.EOF:
			return err
		default:
			time.Sleep(time.Millisecond)
		}
	}
	return nil
}
