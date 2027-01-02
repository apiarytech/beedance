//go:build linux || darwin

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
	"os"
	"syscall"
)

// readNow reads f past package os, which would wait for a byte where f is
// not blocking: nothing to read is no bytes and no error.
func readNow(f *os.File) func([]byte) (int, error) {
	return func(b []byte) (int, error) {
		n, err := syscall.Read(int(f.Fd()), b)
		if err == syscall.EAGAIN || err == syscall.EINTR {
			return 0, nil
		}
		return max(n, 0), err
	}
}
