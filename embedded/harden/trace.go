/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package harden

import (
	"errors"
	"fmt"
	"hash/crc32"
	"sort"
	"time"

	"github.com/apiarytech/beedance/object"
	"github.com/apiarytech/beedance/stdlib"
	"github.com/apiarytech/beedance/vm"
)

// MaxTraceScans bounds a trace: a board's heap holds its record.
const MaxTraceScans = 1000

// TraceOptions say how Trace runs an image.
type TraceOptions struct {
	// Scans is how many scans to run, 1 .. MaxTraceScans.
	Scans int
	// Interval is the clock's step a scan: scan n reads n*Interval, the
	// initialization 0, as a debugger's session (vmdebug) counts it.
	Interval time.Duration
	// Inputs, by scan from 1, are set before that scan: by address, a
	// BOOL or a number, given the kind of the value the address holds (as
	// a board's pins are).
	Inputs map[int]map[string]any
	// InputsOf, if not nil, gives a scan's inputs instead of Inputs: a
	// board builds each scan's when it comes, not every scan's at once.
	// Trace does not keep what it returns past the scan.
	InputsOf func(scan int) map[string]any
	// Slots and Addresses are the globals and located variables whose
	// values each scan reports, in this order.
	Slots     []int
	Addresses []string
	// VMOptions size the VMs' stacks.
	VMOptions []vm.Option
	// Every, if not nil, is called after each scan: a board feeds its
	// watchdog in it.
	Every func()
	// OnScan, if not nil, is given each scan as it ends, and Trace keeps
	// none: a board whose heap is small sends them on as they come. Its
	// Values are the scan's, to copy before the next.
	OnScan func(s TraceScan)
}

// TraceScan is what one scan of a trace left.
type TraceScan struct {
	// Sum is the CRC-32 of every global, then every located variable by
	// address, encoded as the RETAIN variables are; a value the encoding
	// does not cover counts as one byte.
	Sum uint32
	// Values are the values of TraceOptions' Slots and Addresses.
	Values []object.Object
}

// ErrTraceScans is the error of a trace of too few or too many scans.
var ErrTraceScans = errors.New("harden: a trace runs 1 to 1000 scans")

// Trace runs im from its initialization for o.Scans scans on a clock
// that counts scans, not time, and returns what each scan left: two
// engines, or a board and a host, that agree on every scan's Sum ran the
// program alike. It drives no pins and shares nothing with a PLC's Run
// but the built-in functions, so it may run between a PLC's scans.
func Trace(im Image, o TraceOptions) ([]TraceScan, error) {
	if o.Scans < 1 || o.Scans > MaxTraceScans {
		return nil, ErrTraceScans
	}
	object.FinalizeBuiltins()
	scan := 0
	builtins := stdlib.ClockBuiltins(func() time.Duration { return time.Duration(scan) * o.Interval })
	globals := make([]object.Object, im.Globals)
	initVM := vm.NewWithGlobalsStore(im.Init, globals, o.VMOptions...)
	for idx, b := range builtins {
		initVM.SetBuiltin(idx, b)
	}
	if err := initVM.Run(); err != nil {
		return nil, fmt.Errorf("initialization: %w", err)
	}
	io := initVM.IO()
	initVM = nil
	scanVM := vm.NewWithGlobalsStore(im.Scan, globals, o.VMOptions...)
	for idx, b := range builtins {
		scanVM.SetBuiltin(idx, b)
	}
	for addr, v := range io {
		scanVM.IO()[addr] = v
	}
	var out []TraceScan
	if o.OnScan == nil {
		out = make([]TraceScan, 0, o.Scans)
	}
	var buf []byte
	var values []object.Object
	for scan = 1; scan <= o.Scans; scan++ {
		in := o.Inputs[scan]
		if o.InputsOf != nil {
			in = o.InputsOf(scan)
		}
		if err := setInputs(scanVM.IO(), in); err != nil {
			return out, fmt.Errorf("scan %d: %w", scan, err)
		}
		scanVM.Reset()
		if err := scanVM.Run(); err != nil {
			return out, fmt.Errorf("scan %d: %w", scan, err)
		}
		if RepairSingletons() {
			return out, fmt.Errorf("scan %d: %w", scan, ErrSingletons)
		}
		var s TraceScan
		s.Sum, buf = traceSum(buf[:0], globals, scanVM.IO())
		if o.OnScan != nil {
			// The values as they are: OnScan copies what it keeps.
			values = values[:0]
			for _, i := range o.Slots {
				var v object.Object
				if i >= 0 && i < len(globals) {
					v = globals[i]
				}
				values = append(values, v)
			}
			for _, a := range o.Addresses {
				values = append(values, scanVM.IO()[a])
			}
			s.Values = values
			o.OnScan(s)
		} else {
			for _, i := range o.Slots {
				var v object.Object
				if i >= 0 && i < len(globals) {
					v = snapshotValue(globals[i])
				}
				s.Values = append(s.Values, v)
			}
			for _, a := range o.Addresses {
				s.Values = append(s.Values, snapshotValue(scanVM.IO()[a]))
			}
			out = append(out, s)
		}
		if o.Every != nil {
			o.Every()
		}
	}
	return out, nil
}

// traceSum is a scan's Sum; buf is reused from scan to scan.
func traceSum(buf []byte, globals []object.Object, io map[string]object.Object) (uint32, []byte) {
	for _, g := range globals {
		start := len(buf)
		var ok bool
		if buf, ok = appendValue(buf, g); !ok {
			buf = append(buf[:start], tagSkip)
		}
	}
	addrs := make([]string, 0, len(io))
	for a := range io {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	for _, a := range addrs {
		buf = appendString(buf, a)
		start := len(buf)
		var ok bool
		if buf, ok = appendValue(buf, io[a]); !ok {
			buf = append(buf[:start], tagSkip)
		}
	}
	return crc32.ChecksumIEEE(buf), buf
}

// snapshotValue copies an elementary value, so a later scan cannot change
// it; any other is reported as it is.
func snapshotValue(o object.Object) object.Object {
	switch o.(type) {
	case *object.Array, *object.Hash, nil:
		return o
	}
	if b, ok := appendValue(nil, o); ok {
		d := decoder{b: b}
		if v := d.any(); !d.err && len(d.b) == 0 {
			return v
		}
	}
	return o
}

// setInputs sets the inputs of a scan, each of the kind its address
// holds.
func setInputs(io map[string]object.Object, in map[string]any) error {
	for addr, v := range in {
		cur := io[addr]
		var o object.Object
		switch x := v.(type) {
		case bool:
			o = &object.Boolean{Value: x}
		case float64:
			o = number(cur, x)
		case int:
			o = number(cur, float64(x))
		}
		if o == nil {
			return fmt.Errorf("%s: %v does not fit a %s", addr, v, kindOf(cur))
		}
		io[addr] = o
	}
	return nil
}

func kindOf(o object.Object) string {
	if o == nil {
		return "variable the program does not have"
	}
	return string(o.Type())
}

// number returns n as a value of cur's kind; nil for a kind that is not a
// number.
func number(cur object.Object, n float64) object.Object {
	switch cur.(type) {
	case *object.SInt:
		return &object.SInt{Value: int8(n)}
	case *object.USInt:
		return &object.USInt{Value: uint8(n)}
	case *object.Int:
		return &object.Int{Value: int16(n)}
	case *object.UInt:
		return &object.UInt{Value: uint16(n)}
	case *object.DInt:
		return &object.DInt{Value: int32(n)}
	case *object.UDInt:
		return &object.UDInt{Value: uint32(n)}
	case *object.LInt:
		return &object.LInt{Value: int64(n)}
	case *object.ULInt:
		return &object.ULInt{Value: uint64(n)}
	case *object.Byte:
		return &object.Byte{Value: byte(n)}
	case *object.Word:
		return &object.Word{Value: uint16(n)}
	case *object.DWord:
		return &object.DWord{Value: uint32(n)}
	case *object.LWord:
		return &object.LWord{Value: uint64(n)}
	case *object.Real:
		return &object.Real{Value: n}
	case *object.LReal:
		return &object.LReal{Value: n}
	}
	return nil
}
