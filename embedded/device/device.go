/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

// Package device says which board a firmware runs on: the chip's model and
// a serial unique to the board, read from the chip, so that it does not
// move with the firmware to another board.
//
// | Chip | Model | Serial |
// |---|---|---|
// | RP2040, RP2350 (Pico, Pico 2) | `RP2040`, `RP2350` | the flash chip's 64-bit unique ID, 8 bytes |
// | ESP32, ESP32-C3, ESP32-S3, ESP32-C6 | `ESP32`, `ESP32-C3`, `ESP32-S3`, `ESP32-C6` | the factory MAC address in eFuse, 6 bytes |
// | any other TinyGo target | `unknown` | none |
// | not TinyGo (tests, a host) | `host` | a fixed value, `HostSerial` |
//
// The serial is read once, at the first call, and kept. One of all zeros or
// all ones is no serial: Serial returns nil.
package device

import "encoding/hex"

// HostSerial is the serial reported where the program is not built with
// TinyGo, so tests on a host see a stable value.
var HostSerial = []byte("beedance")

var (
	read   bool
	serial []byte
)

// Serial returns the board's unique serial, or nil where the chip has none
// this package can read. The caller may keep or change the slice.
func Serial() []byte {
	if !read {
		serial = readSerial()
		if blank(serial) {
			serial = nil
		}
		read = true
	}
	if serial == nil {
		return nil
	}
	return append([]byte(nil), serial...)
}

// SerialString returns Serial in lowercase hexadecimal, "" where there is
// none.
func SerialString() string {
	return hex.EncodeToString(Serial())
}

// Model returns the chip's model, as in the package's table.
func Model() string {
	return model
}

// blank reports a serial of all zeros or all ones: no chip is made with
// one, and an emulator that does not model the ID reads one (rp2040js
// answers the flash's unique ID with zeros).
func blank(b []byte) bool {
	zeros, ones := true, true
	for _, c := range b {
		zeros = zeros && c == 0
		ones = ones && c == 0xff
	}
	return zeros || ones
}

// macFromEfuse puts a MAC address held in eFuse in the order it is
// written: low holds its last four bytes, the low 16 bits of high its first
// two, as ESP-IDF reads them.
func macFromEfuse(low, high uint32) []byte {
	return []byte{
		byte(high >> 8), byte(high),
		byte(low >> 24), byte(low >> 16), byte(low >> 8), byte(low),
	}
}
