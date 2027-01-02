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
	"errors"
	"io"
	"testing"
	"time"
)

// TestSettle: what a port holds as it is opened is read away, an empty read
// between its pieces is not its end, a port that never stops is given up
// on, and one that is gone says so.
func TestSettle(t *testing.T) {
	held := []string{"ESP-ROM:esp32s3-20210327\r\nBuild", "", "", `{"status":{"slot":1,`}
	read := func(b []byte) (int, error) {
		if len(held) == 0 {
			return 0, io.EOF
		}
		n := copy(b, held[0])
		held = held[1:]
		return n, nil
	}
	if err := settle(read, 30*time.Millisecond, time.Second); err != nil || len(held) != 0 {
		t.Errorf("held %q, %v; want it all read", held, err)
	}

	start := time.Now()
	chatter := func(b []byte) (int, error) { time.Sleep(time.Millisecond); return copy(b, "x"), nil }
	if err := settle(chatter, 30*time.Millisecond, 100*time.Millisecond); err != nil || time.Since(start) < 100*time.Millisecond {
		t.Errorf("a port that is never quiet: %v after %v", err, time.Since(start))
	}

	gone := errors.New("unplugged")
	if err := settle(func([]byte) (int, error) { return 0, gone }, time.Second, time.Second); err != gone {
		t.Errorf("a port that is gone: %v", err)
	}
}
