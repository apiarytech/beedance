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
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	procGetCommState   = kernel32.NewProc("GetCommState")
	procSetCommState   = kernel32.NewProc("SetCommState")
	procSetCommTimeout = kernel32.NewProc("SetCommTimeouts")
)

// dcb is the Win32 DCB structure.
type dcb struct {
	DCBlength  uint32
	BaudRate   uint32
	Flags      uint32
	wReserved  uint16
	XonLim     uint16
	XoffLim    uint16
	ByteSize   byte
	Parity     byte
	StopBits   byte
	XonChar    byte
	XoffChar   byte
	ErrorChar  byte
	EofChar    byte
	EvtChar    byte
	wReserved1 uint16
}

type commTimeouts struct {
	ReadIntervalTimeout         uint32
	ReadTotalTimeoutMultiplier  uint32
	ReadTotalTimeoutConstant    uint32
	WriteTotalTimeoutMultiplier uint32
	WriteTotalTimeoutConstant   uint32
}

// readWait is how long, in milliseconds, one read of a COM port waits.
const readWait = 200

// openSerial opens a COM port raw, 8N1 at baud, DTR on and RTS off unless
// l says otherwise (a USB CDC device such as a Pico sends only with DTR
// on; on an ESP32 board the bridge's RTS is wired to the chip's reset, so
// RTS on would hold it in reset for as long as the port is open, and DTR
// often to its BOOT pin); reads return as soon as a byte arrives.
func openSerial(path string, baud int, l lines) (io.ReadWriteCloser, error) {
	if !strings.HasPrefix(path, `\\.\`) {
		path = `\\.\` + path // the device namespace: COM10 and above need it
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	h := f.Fd()
	var d dcb
	d.DCBlength = uint32(unsafe.Sizeof(d))
	if ok, _, err := procGetCommState.Call(h, uintptr(unsafe.Pointer(&d))); ok == 0 {
		f.Close()
		return nil, fmt.Errorf("%s is not a serial port: %v", path, err)
	}
	const (
		fBinary          = 1 << 0
		fDtrControlOn    = 1 << 4
		fRtsControlOn    = 1 << 12
		dtrRtsAndControl = 0x3<<4 | 0x3<<12 | 1<<1 | 1<<2 | 1<<3 | 1<<6 | 1<<8 | 1<<9 // fParity..fInX, flow
	)
	d.BaudRate = uint32(baud)
	d.Flags = d.Flags&^dtrRtsAndControl | fBinary
	if l.dtr == nil || *l.dtr {
		d.Flags |= fDtrControlOn
	}
	if l.rts != nil && *l.rts {
		d.Flags |= fRtsControlOn
	}
	d.ByteSize, d.Parity, d.StopBits = 8, 0, 0 // 8N1
	if ok, _, err := procSetCommState.Call(h, uintptr(unsafe.Pointer(&d))); ok == 0 {
		f.Close()
		return nil, fmt.Errorf("configure %s: %v", path, err)
	}
	// A read returns when a byte arrives, or with none after readWait;
	// serialPort then reads again. Closing the port waits for the read under
	// way, so one without an end kept the port open for good after a board
	// stopped answering.
	t := commTimeouts{ReadIntervalTimeout: 0xFFFFFFFF, ReadTotalTimeoutMultiplier: 0xFFFFFFFF, ReadTotalTimeoutConstant: readWait}
	if ok, _, err := procSetCommTimeout.Call(h, uintptr(unsafe.Pointer(&t))); ok == 0 {
		f.Close()
		return nil, fmt.Errorf("configure %s: %v", path, err)
	}
	if err := settle(f.Read, settleQuiet, settleMax); err != nil {
		f.Close()
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return serialPort{f}, nil
}

// serialPort is an open COM port. Some drivers (a CH340's, on the first
// read after the port is opened) end a read with no bytes before one has
// arrived, whatever the timeouts say; os.File calls that io.EOF, and the
// reply would then be taken for the next request's. A COM port has no end:
// serialPort reads again. A port that is closed or unplugged still fails.
type serialPort struct {
	*os.File
}

func (p serialPort) Read(b []byte) (int, error) { return readOn(p.File, b) }

// readOn reads from r until a byte or an error other than io.EOF comes.
func readOn(r io.Reader, b []byte) (int, error) {
	for {
		n, err := r.Read(b)
		if n > 0 || err != io.EOF || len(b) == 0 {
			return n, err
		}
		time.Sleep(time.Millisecond)
	}
}
