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
	"strconv"
	"strings"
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
