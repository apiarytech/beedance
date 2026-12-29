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
	"io"
	"os"
	"testing"
)

// emptyFirst ends its first reads with nothing, as a CH340's driver does
// after the port is opened, then gives a line, then says it is closed.
type emptyFirst struct{ reads int }

func (e *emptyFirst) Read(b []byte) (int, error) {
	e.reads++
	switch {
	case e.reads < 3:
		return 0, io.EOF
	case e.reads == 3:
		return copy(b, "{}\n"), nil
	}
	return 0, os.ErrClosed
}

func TestSerialReadsOnAfterAnEmptyRead(t *testing.T) {
	r, b := &emptyFirst{}, make([]byte, 16)
	if n, err := readOn(r, b); err != nil || string(b[:n]) != "{}\n" {
		t.Fatalf("read %q, %v; want the line after the empty reads", b[:n], err)
	}
	if n, err := readOn(r, b); n != 0 || err != os.ErrClosed {
		t.Fatalf("read %d, %v after the port closed; want os.ErrClosed", n, err)
	}
}
