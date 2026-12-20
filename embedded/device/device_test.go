/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package device

import (
	"bytes"
	"testing"
)

func TestMacFromEfuse(t *testing.T) {
	// A MAC 24:0a:c4:12:34:56 is held as low 0xc4123456, high 0x240a
	// (the CRC above bit 16 is ignored).
	for _, tc := range []struct {
		low, high uint32
		want      []byte
	}{
		{0xc4123456, 0x240a, []byte{0x24, 0x0a, 0xc4, 0x12, 0x34, 0x56}},
		{0xc4123456, 0x7f240a, []byte{0x24, 0x0a, 0xc4, 0x12, 0x34, 0x56}},
		{0, 0, []byte{0, 0, 0, 0, 0, 0}},
	} {
		if got := macFromEfuse(tc.low, tc.high); !bytes.Equal(got, tc.want) {
			t.Errorf("macFromEfuse(%#x, %#x) = %x, want %x", tc.low, tc.high, got, tc.want)
		}
	}
}

func TestHost(t *testing.T) {
	if Model() != "host" {
		t.Errorf("Model() = %q, want host", Model())
	}
	s := Serial()
	if !bytes.Equal(s, HostSerial) {
		t.Fatalf("Serial() = %q, want %q", s, HostSerial)
	}
	s[0] ^= 0xff
	if !bytes.Equal(Serial(), HostSerial) {
		t.Error("changing the returned slice changed the serial")
	}
	if got, want := SerialString(), "62656564616e6365"; got != want {
		t.Errorf("SerialString() = %q, want %q", got, want)
	}
}

func TestBlank(t *testing.T) {
	for _, tc := range []struct {
		b    []byte
		want bool
	}{
		{nil, true},
		{[]byte{0, 0, 0, 0, 0, 0, 0, 0}, true},
		{[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, true},
		{[]byte{0, 0, 0, 0, 0, 1}, false},
		{[]byte{0xe6, 0x60, 0x38, 0xb7, 0x13, 0x5f, 0x2b, 0x2c}, false},
	} {
		if got := blank(tc.b); got != tc.want {
			t.Errorf("blank(%x) = %v, want %v", tc.b, got, tc.want)
		}
	}
}
