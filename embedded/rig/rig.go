/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

// Package rig is a controller on the rig protocol (doc/hil.md): a Board
// of pins served as a hardware-in-the-loop rig, and, with a harden.PLC
// beside it, a PLC that says who it is (identify), reports the program it
// runs (status), takes a new one while it runs (update.begin,
// update.write, update.commit: PLC.BeginUpdate's sequence over the wire),
// and runs one a trace at a time, scan by scan, for a golden suite
// (trace: harden.Trace over the wire).
//
// It is plain Go on the standard library, built the same for firmware
// (TinyGo) and for a host: a firmware's serial loop feeds Handle a line at
// a time; a host serves a connection with Serve. The pins are functions
// the firmware wires (Board); Virtual is a board in software, its outputs
// wired to its inputs, for tests and for a controller emulated on a
// computer.
//
//	board := rig.NewVirtual("esp32", "0001")
//	c := rig.New(board, program.PLC) // program: embedded.GenerateEmbeddedProgram
//	go c.Serve(ctx, conn)
//	program.Run(0, c.OnScan)
package rig

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apiarytech/beedance/embedded/harden"
	"github.com/apiarytech/beedance/object"
	"github.com/apiarytech/beedance/vm"
)

// DefaultHostTimeout is how long the host may say nothing within a run
// before the outputs are made safe.
const DefaultHostTimeout = 2 * time.Second

// MaxLine bounds one line of the protocol: an update's part, encoded,
// and its JSON around it.
const MaxLine = 1 << 20

// Board is a controller's I/O, by address in upper case (%IX0.0, %QX0.0,
// %IW0), as the firmware wires it. A function that is nil or absent is a
// point the board does not have.
type Board struct {
	// Model names the board (pico, esp32); Firmware its firmware's version.
	Model, Firmware string
	// Serial, if not nil, returns the board's own serial: the Pico's flash
	// ID, the ESP32's eFuse MAC (embedded/device); "" when it has none.
	Serial func() string
	// DigitalIn reads an input; DigitalOut drives an output; AnalogIn
	// reads an analog input, 0 .. 4095.
	DigitalIn  map[string]func() bool
	DigitalOut map[string]func(bool)
	AnalogIn   map[string]func() int
	// SetInput, if not nil, sets an input from the host (op set): a
	// board in software has it, hardware has not.
	SetInput func(addr string, v any) error
}

// Safe sets every output low: the safe state.
func (b *Board) Safe() {
	for _, set := range b.DigitalOut {
		set(false)
	}
}

// Supported reports whether the board has the point p, with a type it fits.
func (b *Board) Supported(p Point) error {
	addr, typ := strings.ToUpper(p.Address), strings.ToUpper(p.Type)
	_, din := b.DigitalIn[addr]
	_, dout := b.DigitalOut[addr]
	_, ain := b.AnalogIn[addr]
	switch {
	case din || dout:
		if typ != "BOOL" {
			return fmt.Errorf("%s is a digital point: BOOL, not %s", p.Address, p.Type)
		}
	case ain:
		switch typ {
		case "SINT", "USINT", "INT", "UINT", "DINT", "UDINT", "LINT", "ULINT",
			"BYTE", "WORD", "DWORD", "LWORD", "REAL", "LREAL":
		default:
			return fmt.Errorf("%s is an analog input (0..4095): not a %s", p.Address, p.Type)
		}
	default:
		return fmt.Errorf("%s is not wired on this board", p.Address)
	}
	return nil
}

// Point is an I/O point of a test, as begin lists them.
type Point struct {
	Address string `json:"address"`
	Type    string `json:"type"`
}

// Identity is what the controller says of itself (op identify), the
// same as sil.Identity with Download added.
type Identity struct {
	Serial   string `json:"serial"`
	Model    string `json:"model"`
	Firmware string `json:"firmware,omitempty"`
	// Download reports whether it takes a program (the update ops): it
	// runs a PLC with program slots.
	Download bool `json:"download"`
}

// Status is the state of the program the controller runs (op status).
type Status struct {
	// Slot is the slot the program runs from; -1 is the golden image.
	Slot int `json:"slot"`
	// Checksum is the image's (harden.Image.Checksum), the same the
	// image op of the WebAssembly module reports.
	Checksum uint32 `json:"checksum"`
	// Scans counts the scans since the controller started.
	Scans int64 `json:"scans"`
	// Trial is true while a new program runs on trial.
	Trial bool `json:"trial"`
	// Updating is true from update.begin until the program committed
	// runs (the scan after the switch), or the update is aborted.
	Updating bool `json:"updating"`
	// Running is false when the PLC stopped (Stopped says why).
	Running bool `json:"running"`
	// Rollbacks counts the programs rolled back; RollbackErr is the fault
	// that rolled back the last.
	Rollbacks   int    `json:"rollbacks"`
	RollbackErr string `json:"rollbackErr,omitempty"`
	// Faults counts the restarts and rollbacks; Fault is the last fault.
	Faults int    `json:"faults"`
	Fault  string `json:"fault,omitempty"`
	// Stopped is why the PLC stopped, when it has.
	Stopped string `json:"stopped,omitempty"`
	// Licence is what Controller.LicenceStatus says, when the firmware
	// has one.
	Licence any `json:"licence,omitempty"`
	// Inputs and Outputs are the program's located variables after the
	// last scan, by address.
	Inputs  map[string]any `json:"inputs,omitempty"`
	Outputs map[string]any `json:"outputs,omitempty"`
}

// message is a request of the protocol, or an error reply.
type message struct {
	Op      string         `json:"op,omitempty"`
	Test    string         `json:"test,omitempty"`
	Points  []Point        `json:"points,omitempty"`
	Inputs  map[string]any `json:"inputs,omitempty"`
	Outputs map[string]any `json:"outputs,omitempty"`
	// update.begin: the image's size; update.write: the part, base64.
	Size int    `json:"size,omitempty"`
	Data string `json:"data,omitempty"`
	// trace's reply: what each scan left (traceRequest is its request).
	Trace []TraceScan `json:"trace,omitempty"`
	// Replies: identify's Identity, status's Status, or an error.
	Identity *Identity `json:"identity,omitempty"`
	Status   *Status   `json:"status,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// TraceScan is one scan of a trace's reply (harden.TraceScan): the sum
// of every variable, and the values asked for, as JSON values (null for a
// kind status does not report). Values is left out when they are the
// scan before's: a board's reply stays small. Expand fills them in.
type TraceScan struct {
	Sum    uint32 `json:"sum"`
	Values []any  `json:"values,omitempty"`
}

// ExpandTrace fills in the values a trace's reply left out, those of the
// scan before.
func ExpandTrace(t []TraceScan) {
	for i := 1; i < len(t); i++ {
		if t[i].Values == nil {
			t[i].Values = t[i-1].Values
		}
	}
}

// plcState is what status reports of the PLC, copied between scans.
type plcState struct {
	slot        int
	checksum    uint32
	trial       bool
	rollbacks   int
	faults      int
	rollbackErr error
}

// Errors of the controller.
var (
	// ErrNoProgram is the error of the program ops on a board served as
	// a rig alone.
	ErrNoProgram = errors.New("rig: this board runs no program")
	// ErrNotScanning is the error of a program op when the PLC's scans
	// do not come: Run has not started, or has stopped.
	ErrNotScanning = errors.New("rig: the program is not scanning")
	// ErrNoRun is the error of read and write outside a run.
	ErrNoRun = errors.New("rig: no run: begin first")
)

// op is a program op, run by the PLC's goroutine between scans.
type op struct {
	f    func() error
	done chan error
}

// Controller serves a Board, and the PLC that runs on it when it has one.
type Controller struct {
	Board *Board
	// PLC, if not nil, is the program: New sets its SafeState, OnHold and
	// HoldDuringUpdate, and the firmware passes OnScan to its Run.
	PLC *harden.PLC
	// HostTimeout is how long the host may say nothing within a run before
	// the outputs are made safe; 0 is DefaultHostTimeout.
	HostTimeout time.Duration
	// Ops, if not nil, are the firmware's own ops by name (a licence, a
	// ticket): a hook gets the request line and returns the reply, which
	// is sent as it is (nil for {}), or an error. They come before the
	// controller's own ops, on the goroutine that serves the host.
	Ops map[string]func(req []byte) (any, error)
	// LicenceStatus, if not nil, is what status reports as licence.
	LicenceStatus func() any
	// ReplyBuffer, if not nil, is where a trace builds its reply, valid
	// until the next request: a firmware that writes each reply before it
	// reads the next request makes it once, at boot, so that a trace's
	// reply never asks a fragmented heap for a new piece as it grows. A
	// longer reply grows it, and the longer buffer is kept.
	ReplyBuffer []byte
	// ClearStack is the bytes of stack a trace clears when it is done, on
	// the PLC's goroutine that ran it and on the host's that decoded its
	// image (harden.ClearStack): under TinyGo, words left there kept a
	// trace's image, VMs and values on the heap until the next trace. 0
	// clears none; it must leave room on both goroutines' stacks.
	ClearStack int

	mu       sync.Mutex
	running  bool // a test's run: the host drives the pins
	timedOut bool
	points   []Point
	last     time.Time
	scans    int64
	updating bool
	// pending is a committed update the PLC has not switched to yet:
	// status says updating until the scan after the switch, or until a
	// rollback, so a host never begins the next download too soon.
	pending          bool
	pendingFrom      int
	pendingRollbacks int
	// plc is the PLC's state as of the last scan or hold, taken on the
	// PLC's goroutine (snapshot): status reads it, not the PLC, which the
	// host's goroutine must not touch while Run runs.
	plc     plcState
	fault   error
	stopped error
	// traceStack is the operand stack every trace's VMs run on, made by
	// the first: a board's heap, fragmented by the PLC and the traces
	// before, may have no free piece a stack's size (2 KB on the classic
	// ESP32) for a new one. traceMu keeps one trace on it at a time.
	traceMu    sync.Mutex
	traceStack []object.Object

	inputs  map[string]any
	outputs map[string]any
	sum     uint32              // the checksum of the image sumOf, for status
	sumOf   [2]*object.Bytecode // the image sum is of
	ops     chan op
}

// New returns a controller for board. plc may be nil: the board is then a
// rig alone. With a PLC, its SafeState makes the board safe, an update
// holds the scans (HoldDuringUpdate, OnHold), and the firmware runs it
// with c.OnScan:
//
//	program.Run(0, c.OnScan)
func New(board *Board, plc *harden.PLC) *Controller {
	c := &Controller{Board: board, PLC: plc, ops: make(chan op, 4), inputs: map[string]any{}, outputs: map[string]any{}}
	if plc != nil {
		c.plc = plcState{slot: -1, checksum: plc.GoldenChecksum} // until the first scan
		safe := plc.SafeState
		plc.SafeState = func(err error) {
			board.Safe()
			c.mu.Lock()
			if err != harden.ErrUpdating {
				c.fault = err
			}
			c.mu.Unlock()
			if safe != nil {
				safe(err)
			}
		}
		plc.HoldDuringUpdate = true
		plc.OnHold = func() {
			c.mu.Lock()
			c.snapshot()
			c.mu.Unlock()
			c.pump()
		}
	}
	return c
}

// snapshot copies the PLC's state for status. On the PLC's goroutine,
// under c.mu.
func (c *Controller) snapshot() {
	p := c.PLC
	im := p.Image()
	if im.Init != c.sumOf[0] || im.Scan != c.sumOf[1] {
		// The checksum encodes the image's constants afresh: once an
		// image, not once a scan, on a board whose heap is small.
		c.sum, c.sumOf = im.Checksum(), [2]*object.Bytecode{im.Init, im.Scan}
	}
	c.plc = plcState{slot: p.Active(), checksum: c.sum, trial: p.OnTrial(),
		rollbacks: p.Rollbacks, faults: p.Faults, rollbackErr: p.RollbackErr}
	if c.pending && (c.plc.slot != c.pendingFrom || c.plc.rollbacks != c.pendingRollbacks) {
		c.pending = false // switched to the new program, or rolled back
	}
}

// Stopped records that the PLC's Run returned with err: status says so.
func (c *Controller) Stopped(err error) {
	c.mu.Lock()
	c.stopped = err
	if err == nil {
		c.stopped = errors.New("the program ended")
	}
	c.mu.Unlock()
}

// Handle answers one request, a line of the protocol, with its reply and
// a newline: what a firmware's serial loop writes back.
func (c *Controller) Handle(line []byte) []byte {
	rep := c.handle(line)
	if raw, ok := rep.(rawReply); ok {
		return append(raw, '\n')
	}
	out, err := json.Marshal(rep)
	if err != nil {
		out = []byte(`{"error":"cannot encode the reply"}`)
	}
	return append(out, '\n')
}

// Tick makes the outputs safe when the host has said nothing for
// HostTimeout within a run: a firmware calls it while it waits for a byte;
// Serve calls it itself.
func (c *Controller) Tick() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running && time.Since(c.last) > c.timeout() {
		c.Board.Safe()
		c.running, c.timedOut = false, true
	}
}

// Serve serves the protocol on rw, a line a request, until rw ends or ctx
// is done. A host that goes away within a run ends it, the outputs safe.
func (c *Controller) Serve(ctx context.Context, rw io.ReadWriter) error {
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				c.Tick()
			}
		}
	}()
	defer c.endRun()
	in := bufio.NewReaderSize(rw, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := readLine(in)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if _, err := rw.Write(c.Handle(line)); err != nil {
			return err
		}
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		if len(line)+len(chunk) > MaxLine {
			return nil, errors.New("rig: line too long")
		}
		line = append(line, chunk...)
		if !isPrefix {
			return line, nil
		}
	}
}

// endRun ends a test's run, the outputs safe.
func (c *Controller) endRun() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		c.Board.Safe()
		c.running = false
	}
}

func (c *Controller) timeout() time.Duration {
	if c.HostTimeout > 0 {
		return c.HostTimeout
	}
	return DefaultHostTimeout
}

// handle answers one request.
func (c *Controller) handle(line []byte) any {
	// The op first: trace reads its image from the line itself, not a
	// copy of it in a string, on a board whose heap is small.
	var head struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return message{Error: "not a rig protocol request: " + err.Error()}
	}
	if _, ok := c.Ops[head.Op]; !ok && strings.EqualFold(head.Op, "trace") {
		// A scan that failed is in the error, the scans before it in the
		// trace.
		return c.trace(line)
	}
	var req message
	if err := json.Unmarshal(line, &req); err != nil {
		return message{Error: "not a rig protocol request: " + err.Error()}
	}
	if f, ok := c.Ops[req.Op]; ok {
		rep, err := f(line)
		if err != nil {
			return message{Error: err.Error()}
		}
		if rep == nil {
			return message{}
		}
		return rep
	}
	var err error
	switch strings.ToLower(req.Op) {
	case "identify":
		id := c.identity()
		return message{Identity: &id}
	case "status":
		s := c.status()
		return message{Status: &s}
	case "set":
		err = c.set(req.Inputs)
	case "update.begin":
		size := req.Size
		err = c.do(func() error {
			if e := c.PLC.BeginUpdate(size); e != nil {
				return e
			}
			c.setUpdating(true)
			return nil
		})
	case "update.write":
		var part []byte
		if part, err = base64.StdEncoding.DecodeString(req.Data); err == nil {
			err = c.do(func() error {
				if e := c.PLC.WriteUpdate(part); e != nil {
					c.setUpdating(false)
					return e
				}
				return nil
			})
		}
	case "update.commit":
		err = c.do(func() error {
			c.setUpdating(false)
			if e := c.PLC.CommitUpdate(); e != nil {
				return e
			}
			c.mu.Lock()
			c.pending, c.pendingFrom, c.pendingRollbacks = true, c.PLC.Active(), c.PLC.Rollbacks
			c.mu.Unlock()
			return nil
		})
	case "update.abort":
		err = c.do(func() error {
			c.PLC.AbortUpdate()
			c.setUpdating(false)
			return nil
		})
	case "begin":
		err = c.begin(req.Points)
	case "end":
		c.endRun()
	case "read":
		var in map[string]any
		if in, err = c.read(); err == nil {
			return message{Inputs: in}
		}
	case "write":
		err = c.write(req.Outputs)
	default:
		err = fmt.Errorf("unknown op %q", req.Op)
	}
	if err != nil {
		return message{Error: err.Error()}
	}
	return message{}
}

func (c *Controller) identity() Identity {
	id := Identity{Model: c.Board.Model, Firmware: c.Board.Firmware}
	if c.Board.Serial != nil {
		id.Serial = c.Board.Serial()
	}
	id.Download = c.PLC != nil && c.PLC.Images != nil
	return id
}

func (c *Controller) status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Status{Slot: -1, Scans: c.scans, Updating: c.updating || c.pending}
	if c.PLC != nil {
		p := c.plc
		s.Slot, s.Checksum, s.Trial = p.slot, p.checksum, p.trial
		s.Rollbacks, s.Faults = p.rollbacks, p.faults
		if p.rollbackErr != nil {
			s.RollbackErr = p.rollbackErr.Error()
		}
		s.Running = c.stopped == nil
		if c.stopped != nil {
			s.Stopped = c.stopped.Error()
		}
	}
	if c.fault != nil {
		s.Fault = c.fault.Error()
	}
	if c.LicenceStatus != nil {
		s.Licence = c.LicenceStatus()
	}
	s.Inputs = copyValues(c.inputs)
	s.Outputs = copyValues(c.outputs)
	return s
}

func copyValues(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// set sets inputs on a board in software.
func (c *Controller) set(inputs map[string]any) error {
	if c.Board.SetInput == nil {
		return errors.New("rig: this board's inputs are its pins: nothing to set")
	}
	for addr, v := range inputs {
		if err := c.Board.SetInput(strings.ToUpper(addr), v); err != nil {
			return err
		}
	}
	return nil
}

// do runs f on the PLC's goroutine, between scans, and waits for it.
func (c *Controller) do(f func() error) error {
	if c.PLC == nil {
		return ErrNoProgram
	}
	c.mu.Lock()
	stopped := c.stopped
	c.mu.Unlock()
	if stopped != nil {
		return fmt.Errorf("%w: %v", ErrNotScanning, stopped)
	}
	o := op{f: f, done: make(chan error, 1)}
	// A timer stopped when done: time.After's would stay on a board's
	// small heap until it fired, one for every op.
	wait := time.NewTimer(c.timeout() * 5)
	defer wait.Stop()
	select {
	case c.ops <- o:
	case <-wait.C:
		return ErrNotScanning
	}
	select {
	case err := <-o.done:
		return err
	case <-wait.C:
		return ErrNotScanning
	}
}

// setUpdating records whether a download is under way, for status.
func (c *Controller) setUpdating(on bool) {
	c.mu.Lock()
	c.updating = on
	c.mu.Unlock()
}

// pump runs the program ops that wait. The PLC calls it between scans
// (OnScan) and while an update holds the program (OnHold).
func (c *Controller) pump() {
	for {
		select {
		case o := <-c.ops:
			o.done <- o.f()
		default:
			return
		}
	}
}

// OnScan is for PLC.Run: after each scan it drives the outputs from the
// program's %Q variables and reads the pins into its %I variables for the
// next scan, unless a test's run has the pins; then it runs the program
// ops that wait.
func (c *Controller) OnScan(m *vm.VM) {
	c.mu.Lock()
	io := m.IO()
	if !c.running {
		for addr, v := range io {
			if set, ok := c.Board.DigitalOut[strings.ToUpper(addr)]; ok {
				if b, ok := v.(*object.Boolean); ok {
					set(b.Value)
				}
			}
		}
		for addr, v := range io {
			a := strings.ToUpper(addr)
			if get, ok := c.Board.DigitalIn[a]; ok {
				// A new object only on a change: the VM may hold its shared
				// TRUE and FALSE here, so never a write in place.
				if b, ok := v.(*object.Boolean); !ok || b.Value != get() {
					io[addr] = &object.Boolean{Value: get()}
				}
			} else if get, ok := c.Board.AnalogIn[a]; ok {
				if o := analog(v, get()); o != nil {
					io[addr] = o
				}
			}
		}
	}
	c.scans++
	c.snapshot()
	clear(c.inputs)
	clear(c.outputs)
	for addr, v := range io {
		p := plain(v)
		if p == nil {
			continue
		}
		if strings.HasPrefix(strings.ToUpper(addr), "%Q") {
			c.outputs[addr] = p
		} else {
			c.inputs[addr] = p
		}
	}
	c.mu.Unlock()
	c.pump()
}

// traceRequest is trace's request: the image ("data", read from the line
// by lineBase64), the scans to run and the first to report (from, 1 if
// less), the clock's step a scan in microseconds, the inputs before each
// scan (by scan from 1), and the globals and addresses whose values each
// scan reports. A long trace comes in windows, from one scan to the next:
// each runs from the initialization again.
type traceRequest struct {
	Scans      int                    `json:"scans"`
	From       int                    `json:"from"`
	IntervalUs int                    `json:"interval_us"`
	Set        map[int]map[string]any `json:"set"`
	Slots      []int                  `json:"slots"`
	Addresses  []string               `json:"addresses"`
	// Staged traces the update written by update.begin and update.write,
	// not committed, in place of data: an image too long for one line.
	// The update stays as it was; update.abort ends it.
	Staged bool `json:"staged"`
	// inputs are Set as parseTraceRequest reads it: a list, not a map a
	// scan, which is most of a lesson's request on a board's heap.
	inputs []traceInput
}

// traceInput is an input of a trace's request: set before scan.
type traceInput struct {
	scan  int
	addr  string
	value any
}

// lineBase64 decodes the base64 string of a request's field from the line
// itself: the field's text is not copied into a string first.
func lineBase64(line []byte, field string) ([]byte, error) {
	return lineBase64Into(nil, line, field)
}

// lineBase64Into is lineBase64 decoding into dst when it holds the bytes,
// else into a slice of its own.
func lineBase64Into(dst []byte, line []byte, field string) ([]byte, error) {
	key := []byte(`"` + field + `":"`)
	i := bytes.Index(line, key)
	if i < 0 {
		return nil, fmt.Errorf("no %s", field)
	}
	text := line[i+len(key):]
	end := bytes.IndexByte(text, '"')
	if end < 0 || bytes.IndexByte(text[:end], '\\') >= 0 {
		return nil, fmt.Errorf("%s is not plain base64", field)
	}
	text = text[:end]
	n := base64.StdEncoding.DecodedLen(len(text))
	out := dst[:0]
	if cap(dst) < n {
		out = make([]byte, n)
	}
	n, err := base64.StdEncoding.Decode(out[:n], text)
	return out[:n], err
}

// inputsOf gives a scan's inputs from the request's list, in one map
// reused from scan to scan; nil for a request with none.
func inputsOf(list []traceInput) func(int) map[string]any {
	if list == nil {
		return nil
	}
	m := map[string]any{}
	return func(scan int) map[string]any {
		clear(m)
		for _, in := range list {
			if in.scan == scan {
				m[in.addr] = in.value
			}
		}
		return m
	}
}

// ErrTraceUpdating is trace's error while a download is under way.
var ErrTraceUpdating = errors.New("rig: a download is under way: trace after it")

// trace runs the image a request carries for its scans, from its
// initialization, on a clock that counts scans (harden.Trace), and says
// what each scan left: the reply, a message with Trace and Error, written
// as each scan ends. It drives no pins, and the program the controller
// runs keeps its variables: its scans wait while the trace runs, between
// two of them.
// traceReplyStart is the bytes of ReplyBuffer a trace's reply has written
// when it decodes the image into the rest.
const traceReplyStart = 16

func (c *Controller) trace(line []byte) rawReply {
	out := make([]byte, 0, 512)
	if c.ReplyBuffer != nil {
		out = c.ReplyBuffer[:0]
	}
	out = append(out, `{"trace":[`...)
	n := 0
	end := func(err error) rawReply {
		if n == 0 {
			out = out[:1] // {
		} else {
			out = append(out, ']')
		}
		if err != nil {
			if n > 0 {
				out = append(out, ',')
			}
			out = append(out, `"error":`...)
			out = appendJSONString(out, err.Error())
		}
		out = append(out, '}')
		if c.ReplyBuffer != nil {
			c.ReplyBuffer = out[:0]
		}
		return rawReply(out)
	}
	req, err := parseTraceRequest(line)
	if err != nil {
		return end(err)
	}
	var data []byte
	var im harden.Image
	if req.Staged {
		// Decoded on the PLC's goroutine: the image may be in the
		// buffer a reload reads the program into (harden.PLC.ImageBuffer).
		err = c.do(func() error {
			d, e := c.PLC.StagedImage()
			if e == nil {
				im, e = harden.DecodeImage(d)
			}
			return e
		})
	} else {
		// The image is decoded into ReplyBuffer past the reply's start:
		// it is done with, decoded into objects, before the reply
		// reaches it.
		var into []byte
		if c.ReplyBuffer != nil && cap(c.ReplyBuffer) > traceReplyStart {
			into = c.ReplyBuffer[traceReplyStart:cap(c.ReplyBuffer)]
		}
		data, err = lineBase64Into(into, line, "data")
		if err == nil {
			im, err = harden.DecodeImage(data)
		}
	}
	if err != nil {
		return end(err)
	}
	// A board's heap is small: the garbage of the requests before goes
	// before the trace makes its VMs.
	runtime.GC()
	o := harden.TraceOptions{
		Scans:     req.Scans,
		Interval:  time.Duration(req.IntervalUs) * time.Microsecond,
		Inputs:    req.Set,
		InputsOf:  inputsOf(req.inputs),
		Slots:     req.Slots,
		Addresses: req.Addresses,
	}
	data = nil
	if req.From < 1 {
		req.From = 1
	}
	// Each scan as TraceScan encodes, its values left out when they are
	// the scan before's: compared as encoded, in two buffers reused.
	var vals, last []byte
	sent := false
	scan := 0
	o.OnScan = func(s harden.TraceScan) {
		if scan++; scan < req.From {
			return
		}
		vals = append(vals[:0], '[')
		for i, v := range s.Values {
			if i > 0 {
				vals = append(vals, ',')
			}
			vals = appendPlain(vals, plain(v))
		}
		vals = append(vals, ']')
		if n > 0 {
			out = append(out, ',')
		}
		n++
		out = append(out, `{"sum":`...)
		out = strconv.AppendUint(out, uint64(s.Sum), 10)
		if !sent || !bytes.Equal(vals, last) {
			out = append(out, `,"values":`...)
			out = append(out, vals...)
			last, sent = append(last[:0], vals...), true
		}
		out = append(out, '}')
	}
	run := func() error {
		c.traceMu.Lock()
		defer c.traceMu.Unlock()
		o.VMOptions = append(o.VMOptions[:len(o.VMOptions):len(o.VMOptions)], vm.WithStackBuffer(&c.traceStack))
		_, e := harden.Trace(im, o)
		harden.ClearStack(c.ClearStack)
		return e
	}
	if c.PLC != nil {
		// A staged trace is of the update being written, so it runs while
		// one is; any trace waits for a committed one to start.
		c.mu.Lock()
		busy := c.pending || c.updating && !req.Staged
		c.mu.Unlock()
		if busy {
			return end(ErrTraceUpdating)
		}
		o.VMOptions, o.Every = c.PLC.VMOptions, c.PLC.Watchdog
		err = c.do(run)
	} else {
		err = run()
	}
	// What run refers to goes now: a word left on a stack that the
	// conservative collector of TinyGo takes for a pointer to it would
	// keep the image and the inputs on a board's heap.
	im, o, req = harden.Image{}, harden.TraceOptions{}, traceRequest{}
	vals, last = nil, nil
	harden.ClearStack(c.ClearStack)
	return end(err)
}

// begin starts a test's run: the host drives the pins until end.
func (c *Controller) begin(points []Point) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range points {
		if err := c.Board.Supported(p); err != nil {
			c.Board.Safe()
			c.running = false
			return err
		}
	}
	c.Board.Safe()
	c.running, c.timedOut, c.points, c.last = true, false, points, time.Now()
	return nil
}

func (c *Controller) inRun() error {
	if c.running {
		c.last = time.Now()
		return nil
	}
	if c.timedOut {
		return fmt.Errorf("the host said nothing for %v: the outputs were made safe; begin again", c.timeout())
	}
	return ErrNoRun
}

func (c *Controller) read() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.inRun(); err != nil {
		return nil, err
	}
	in := map[string]any{}
	for _, p := range c.points {
		addr := strings.ToUpper(p.Address)
		if get, ok := c.Board.DigitalIn[addr]; ok {
			in[p.Address] = get()
		} else if get, ok := c.Board.AnalogIn[addr]; ok {
			in[p.Address] = get()
		}
	}
	return in, nil
}

func (c *Controller) write(outputs map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.inRun(); err != nil {
		return err
	}
	for addr, v := range outputs {
		set, ok := c.Board.DigitalOut[strings.ToUpper(addr)]
		if !ok {
			continue // not one of this board's: begin checked the points
		}
		on, ok := v.(bool)
		if !ok {
			return fmt.Errorf("%s: %v is not a BOOL", addr, v)
		}
		set(on)
	}
	return nil
}

// analog returns n as an object of v's kind, the value the program gave
// the analog input to start (the compiler's integer is a LINT); nil for a
// kind an analog input cannot be.
func analog(v object.Object, n int) object.Object {
	switch v.(type) {
	case *object.SInt:
		return &object.SInt{Value: int8(n)}
	case *object.USInt:
		return &object.USInt{Value: uint8(n)}
	case *object.Int:
		return &object.Int{Value: int16(n)}
	case *object.LInt:
		return &object.LInt{Value: int64(n)}
	case *object.ULInt:
		return &object.ULInt{Value: uint64(n)}
	case *object.Byte:
		return &object.Byte{Value: byte(n)}
	case *object.LWord:
		return &object.LWord{Value: uint64(n)}
	case *object.UInt:
		return &object.UInt{Value: uint16(n)}
	case *object.DInt:
		return &object.DInt{Value: int32(n)}
	case *object.UDInt:
		return &object.UDInt{Value: uint32(n)}
	case *object.Word:
		return &object.Word{Value: uint16(n)}
	case *object.DWord:
		return &object.DWord{Value: uint32(n)}
	case *object.Real:
		return &object.Real{Value: float64(n)}
	case *object.LReal:
		return &object.LReal{Value: float64(n)}
	}
	return nil
}

// jsonReal is f as a JSON value: JSON has no NaN or infinity, so they are the
// strings "NaN", "+Inf" and "-Inf".
func jsonReal(f float64) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "+Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	}
	return f
}

// plain returns v as a JSON value; nil for a kind status does not report.
func plain(v object.Object) any {
	switch x := v.(type) {
	case *object.Boolean:
		return x.Value
	case *object.SInt:
		return x.Value
	case *object.Int:
		return x.Value
	case *object.DInt:
		return x.Value
	case *object.LInt:
		return x.Value
	case *object.USInt:
		return x.Value
	case *object.UInt:
		return x.Value
	case *object.UDInt:
		return x.Value
	case *object.ULInt:
		return x.Value
	case *object.Byte:
		return x.Value
	case *object.Word:
		return x.Value
	case *object.DWord:
		return x.Value
	case *object.LWord:
		return x.Value
	case *object.Real:
		return jsonReal(x.Value)
	case *object.LReal:
		return jsonReal(x.Value)
	case *object.String:
		return x.Value
	case *object.Time:
		return x.Inspect()
	}
	return nil
}
