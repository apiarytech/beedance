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
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"
)

// openSerial opens a serial port raw, 8N1 at baud, its control lines as l
// asks, reads blocking until a byte arrives.
func openSerial(path string, baud int, l lines) (io.ReadWriteCloser, error) {
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	var t syscall.Termios
	if err := termios(f, syscall.TIOCGETA, &t); err != nil {
		f.Close()
		return nil, fmt.Errorf("%s is not a serial port: %w", path, err)
	}
	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR |
		syscall.IGNCR | syscall.ICRNL | syscall.IXON | syscall.IXOFF
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB | syscall.CSTOPB
	t.Cflag |= syscall.CS8 | syscall.CREAD | syscall.CLOCAL
	t.Ispeed, t.Ospeed = uint64(baud), uint64(baud)
	t.Cc[syscall.VMIN], t.Cc[syscall.VTIME] = 0, 1 // while it settles: a read waits 0.1 s at most
	if err := termios(f, syscall.TIOCSETA, &t); err != nil {
		f.Close()
		return nil, fmt.Errorf("configure %s: %w", path, err)
	}
	if err := setLines(f, l); err != nil {
		f.Close()
		return nil, fmt.Errorf("control lines of %s: %w", path, err)
	}
	if err := settle(readNow(f), settleQuiet, settleMax); err != nil {
		f.Close()
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	t.Cc[syscall.VMIN], t.Cc[syscall.VTIME] = 1, 0
	if err := termios(f, syscall.TIOCSETA, &t); err != nil {
		f.Close()
		return nil, fmt.Errorf("configure %s: %w", path, err)
	}
	return f, nil
}

// setLines raises or drops the lines l names, and leaves the others.
func setLines(f *os.File, l lines) error {
	for _, c := range []struct {
		on  *bool
		bit int32
	}{{l.dtr, syscall.TIOCM_DTR}, {l.rts, syscall.TIOCM_RTS}} {
		if c.on == nil {
			continue
		}
		req := uintptr(syscall.TIOCMBIC)
		if *c.on {
			req = syscall.TIOCMBIS
		}
		bit := c.bit
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&bit))); errno != 0 {
			return errno
		}
	}
	return nil
}

func termios(f *os.File, req uintptr, t *syscall.Termios) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(t))); errno != 0 {
		return errno
	}
	return nil
}
