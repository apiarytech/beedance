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

// This file is the rig protocol: an IO over a byte stream (TCP, or a
// serial line through a TCP bridge), so a test rig in any language, on a
// Raspberry Pi, a microcontroller or a PC with an I/O card, puts real I/O
// in the loop. It is JSON, one object per line, a request and its reply:
//
//	→ {"op":"begin","test":"TEST_Fill","engine":"vm","points":[{"address":"%IX0.0","type":"BOOL"}]}
//	← {}
//	→ {"op":"read","t_ms":10}
//	← {"inputs":{"%IX0.0":true,"%IW1":512}}
//	→ {"op":"write","t_ms":10,"outputs":{"%QX0.0":true}}
//	← {}
//	→ {"op":"end"}
//	← {}
//	→ {"op":"identify"}
//	← {"identity":{"serial":"e66038b7135f2b2c","model":"RP2040","firmware":"v1.2.0"}}
//
// identify may come at any time, in a run or not. A reply with "error"
// fails the run. Values are JSON: true and false for
// BOOL, numbers for the integer, REAL and bit string types, strings for
// STRING and for TIME ("T#1.5s"). t_ms is the run's time in milliseconds.

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/apiarytech/beedance/ast"
	"github.com/apiarytech/beedance/object"
)

// rigMessage is a request or a reply of the rig protocol.
type rigMessage struct {
	Op       string         `json:"op,omitempty"`
	Test     string         `json:"test,omitempty"`
	Engine   Engine         `json:"engine,omitempty"`
	Points   []Point        `json:"points,omitempty"`
	TimeMS   *float64       `json:"t_ms,omitempty"`
	Inputs   map[string]any `json:"inputs,omitempty"`
	Outputs  map[string]any `json:"outputs,omitempty"`
	Identity *Identity      `json:"identity,omitempty"`
	// The update ops: update.begin's size, update.write's part (base64),
	// and status's reply.
	Size   int    `json:"size,omitempty"`
	Data   string `json:"data,omitempty"`
	Status any    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Identity is what a rig says of itself in reply to identify.
type Identity struct {
	// Serial is the board's unique serial in hexadecimal, "" where it has
	// none.
	Serial string `json:"serial,omitempty"`
	// Model is the board's or the chip's model, e.g. "RP2040".
	Model string `json:"model,omitempty"`
	// Firmware is the version of the program serving the rig.
	Firmware string `json:"firmware,omitempty"`
	// Download is true when the rig is a controller that takes a program
	// while it runs: the update ops (Programmable).
	Download bool `json:"download,omitempty"`
}

// Programmable is an IO that runs a program and takes a new one: a
// controller (embedded/rig). ServeRig answers status and the update ops
// with it. The sequence is harden.PLC's: BeginUpdate with the image's
// size, WriteUpdate for each part, CommitUpdate; or AbortUpdate.
type Programmable interface {
	// Status reports the program it runs; the reply is sent as it is.
	Status(ctx context.Context) (any, error)
	BeginUpdate(ctx context.Context, size int) error
	WriteUpdate(ctx context.Context, part []byte) error
	CommitUpdate(ctx context.Context) error
	AbortUpdate(ctx context.Context) error
}

// InputSetter is an IO whose inputs the host sets (a board in software).
// ServeRig answers set with it.
type InputSetter interface {
	SetInputs(ctx context.Context, inputs map[string]any) error
}

// Identifier is an IO that can say what it runs on. ServeRig answers
// identify with it.
type Identifier interface {
	Identify(ctx context.Context) (Identity, error)
}

// Requester is an IO that is itself the far end of a rig protocol
// connection, as Rig is. ServeRig passes it the requests it has no case
// for, as they came, and sends back its reply as it came: a firmware's own
// ops reach the board through a bridge that does not know them.
type Requester interface {
	Request(ctx context.Context, line []byte) ([]byte, error)
}

// MaxRigLine bounds one line of the rig protocol.
const MaxRigLine = 1 << 20

// DefaultRigTimeout bounds a request to a rig whose context has no
// deadline: a rig that stops answering fails the run instead of hanging it.
const DefaultRigTimeout = 10 * time.Second

// Rig is an IO served by a rig over the rig protocol.
type Rig struct {
	// Timeout bounds each request without a context deadline; 0 is
	// DefaultRigTimeout. On a connection without deadlines (a Windows COM
	// port) a request that times out closes the connection.
	Timeout time.Duration
	// Part and Gap, if both are set, write a request Part bytes at a time,
	// Gap apart: a board whose receive buffer is small, and that cannot
	// always read while its program scans, keeps up.
	Part int
	Gap  time.Duration

	mu    sync.Mutex
	conn  io.ReadWriteCloser
	in    *bufio.Reader
	types map[string]string // the points' types, by upper-case address
}

var _ IO = (*Rig)(nil)

// DialRig connects to a rig at addr, host:port, over TCP; "tcp://" may
// prefix it.
func DialRig(ctx context.Context, addr string) (*Rig, error) {
	addr = strings.TrimPrefix(addr, "tcp://")
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("rig: %w", err)
	}
	return NewRig(conn), nil
}

// NewRig returns an IO that speaks the rig protocol over conn, e.g. a
// serial port.
func NewRig(conn io.ReadWriteCloser) *Rig {
	return &Rig{conn: conn, in: bufio.NewReaderSize(conn, 64<<10), types: map[string]string{}}
}

// Close closes the connection.
func (r *Rig) Close() error { return r.conn.Close() }

// Begin implements IO.
func (r *Rig) Begin(ctx context.Context, test string, engine Engine, points []Point) error {
	r.mu.Lock()
	r.types = map[string]string{}
	for _, p := range points {
		r.types[strings.ToUpper(p.Address)] = p.Type
	}
	r.mu.Unlock()
	_, err := r.call(ctx, rigMessage{Op: "begin", Test: test, Engine: engine, Points: points})
	return err
}

// Read implements IO.
func (r *Rig) Read(ctx context.Context, t time.Duration) (map[string]object.Object, error) {
	rep, err := r.call(ctx, rigMessage{Op: "read", TimeMS: ms(t)})
	if err != nil {
		return nil, err
	}
	out := map[string]object.Object{}
	for addr, v := range rep.Inputs {
		o, err := ToObject(r.typeOf(addr), v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", addr, err)
		}
		out[addr] = o
	}
	return out, nil
}

// Write implements IO.
func (r *Rig) Write(ctx context.Context, t time.Duration, outputs map[string]object.Object) error {
	vals, err := jsonValues(outputs)
	if err != nil {
		return err
	}
	_, err = r.call(ctx, rigMessage{Op: "write", TimeMS: ms(t), Outputs: vals})
	return err
}

// Identify asks the rig what it runs on. A rig that does not know the op
// answers with an error.
func (r *Rig) Identify(ctx context.Context) (Identity, error) {
	rep, err := r.call(ctx, rigMessage{Op: "identify"})
	if err != nil {
		return Identity{}, err
	}
	if rep.Identity == nil {
		return Identity{}, errors.New("rig identify: no identity in the reply")
	}
	return *rep.Identity, nil
}

// Status asks a controller for the program it runs; the reply is the
// rig's JSON (a map), see embedded/rig.Status.
func (r *Rig) Status(ctx context.Context) (any, error) {
	rep, err := r.call(ctx, rigMessage{Op: "status"})
	if err != nil {
		return nil, err
	}
	if rep.Status == nil {
		return nil, errors.New("rig status: no status in the reply")
	}
	return rep.Status, nil
}

// BeginUpdate starts a download of a program image of size bytes.
func (r *Rig) BeginUpdate(ctx context.Context, size int) error {
	_, err := r.call(ctx, rigMessage{Op: "update.begin", Size: size})
	return err
}

// WriteUpdate sends the next part of the image.
func (r *Rig) WriteUpdate(ctx context.Context, part []byte) error {
	_, err := r.call(ctx, rigMessage{Op: "update.write", Data: base64.StdEncoding.EncodeToString(part)})
	return err
}

// CommitUpdate asks the controller to keep the image: it switches to it
// at the end of the scan, on trial.
func (r *Rig) CommitUpdate(ctx context.Context) error {
	_, err := r.call(ctx, rigMessage{Op: "update.commit"})
	return err
}

// AbortUpdate drops a download.
func (r *Rig) AbortUpdate(ctx context.Context) error {
	_, err := r.call(ctx, rigMessage{Op: "update.abort"})
	return err
}

// Download sends image in parts of part bytes (4096 when part is 0) and
// commits it: the update ops in a row. On an error after update.begin
// the download is aborted.
func (r *Rig) Download(ctx context.Context, image []byte, part int) error {
	if part <= 0 {
		part = 4096
	}
	if err := r.BeginUpdate(ctx, len(image)); err != nil {
		return err
	}
	for off := 0; off < len(image); off += part {
		end := min(off+part, len(image))
		if err := r.WriteUpdate(ctx, image[off:end]); err != nil {
			r.AbortUpdate(ctx)
			return err
		}
	}
	return r.CommitUpdate(ctx)
}

// SetInputs sets inputs on a rig whose board is software.
func (r *Rig) SetInputs(ctx context.Context, inputs map[string]any) error {
	_, err := r.call(ctx, rigMessage{Op: "set", Inputs: inputs})
	return err
}

// End implements IO.
func (r *Rig) End(ctx context.Context) error {
	_, err := r.call(ctx, rigMessage{Op: "end"})
	return err
}

func (r *Rig) typeOf(addr string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.types[strings.ToUpper(addr)]; ok {
		return t
	}
	t, _ := ast.DirectType(addr)
	return t
}

// call sends req and reads its reply, within ctx's deadline when the
// connection has deadlines.
func (r *Rig) call(ctx context.Context, req rigMessage) (rigMessage, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return rigMessage{}, err
	}
	line, err := r.Request(ctx, b)
	if err != nil {
		return rigMessage{}, fmt.Errorf("rig %s: %w", req.Op, err)
	}
	var rep rigMessage
	dec := json.NewDecoder(strings.NewReader(string(line)))
	dec.UseNumber()
	if err := dec.Decode(&rep); err != nil {
		return rigMessage{}, fmt.Errorf("rig %s: %w", req.Op, err)
	}
	if rep.Error != "" {
		return rep, fmt.Errorf("rig %s: %s", req.Op, rep.Error)
	}
	return rep, nil
}

// Request sends line, a request of the rig protocol with no newline, and
// returns the reply's line as it came, an error reply too: for an op this
// client has no method for, such as embedded/rig's trace.
func (r *Rig) Request(ctx context.Context, line []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultRigTimeout
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(timeout)
	}
	dl, canDeadline := r.conn.(interface{ SetDeadline(time.Time) error })
	if canDeadline && dl.SetDeadline(deadline) == nil {
		stop := context.AfterFunc(ctx, func() { dl.SetDeadline(time.Unix(1, 0)) })
		defer stop()
	} else {
		// No deadlines: closing the connection ends a read that waits.
		timer := time.AfterFunc(time.Until(deadline), func() { r.conn.Close() })
		stop := context.AfterFunc(ctx, func() { r.conn.Close() })
		defer func() { timer.Stop(); stop() }()
	}
	out := append(line[:len(line):len(line)], '\n')
	for len(out) > 0 {
		n := len(out)
		if r.Part > 0 && r.Gap > 0 {
			n = min(n, r.Part)
		}
		if _, err := r.conn.Write(out[:n]); err != nil {
			return nil, err
		}
		if out = out[n:]; len(out) > 0 {
			time.Sleep(r.Gap)
		}
	}
	return readRaw(r.in)
}

// ServeRig serves the rig protocol on conn with h, the rig's own I/O, until
// the client closes conn or ctx is done. A test rig is a program around it:
//
//	ln, _ := net.Listen("tcp", ":5000")
//	for {
//		conn, _ := ln.Accept()
//		sil.ServeRig(ctx, conn, myIO) // myIO reads and drives the pins
//	}
//
// If the client goes away within a run, h.End is called, so the rig can
// make the plant safe. identify is answered when h is an Identifier,
// status and the update ops when it is a Programmable, set when it is an
// InputSetter. Any other op is passed to h when it is a Requester, and
// refused when it is not.
func ServeRig(ctx context.Context, conn io.ReadWriter, h IO) error {
	in := bufio.NewReaderSize(conn, 64<<10)
	types := map[string]string{}
	running := false
	defer func() {
		if running {
			h.End(context.WithoutCancel(ctx))
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var req rigMessage
		line, rerr := readLine(in, &req)
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return nil
			}
			return rerr
		}
		var rep rigMessage
		var err error
		t := time.Duration(0)
		if req.TimeMS != nil {
			t = time.Duration(*req.TimeMS * float64(time.Millisecond))
		}
		switch req.Op {
		case "begin":
			types = map[string]string{}
			for _, p := range req.Points {
				types[strings.ToUpper(p.Address)] = p.Type
			}
			if err = h.Begin(ctx, req.Test, req.Engine, req.Points); err == nil {
				running = true
			}
		case "read":
			var in map[string]object.Object
			if in, err = h.Read(ctx, t); err == nil {
				rep.Inputs, err = jsonValues(in)
			}
		case "write":
			out := map[string]object.Object{}
			for addr, v := range req.Outputs {
				typ, ok := types[strings.ToUpper(addr)]
				if !ok {
					typ, _ = ast.DirectType(addr)
				}
				var o object.Object
				if o, err = ToObject(typ, v); err != nil {
					err = fmt.Errorf("%s: %w", addr, err)
					break
				}
				out[addr] = o
			}
			if err == nil {
				err = h.Write(ctx, t, out)
			}
		case "end":
			running = false
			err = h.End(ctx)
		case "identify":
			id, ok := h.(Identifier)
			if !ok {
				err = errors.New("this rig does not identify itself")
				break
			}
			var who Identity
			if who, err = id.Identify(ctx); err == nil {
				rep.Identity = &who
			}
		case "status", "update.begin", "update.write", "update.commit", "update.abort":
			p, ok := h.(Programmable)
			if !ok {
				err = errors.New("this rig runs no program")
				break
			}
			switch req.Op {
			case "status":
				rep.Status, err = p.Status(ctx)
			case "update.begin":
				err = p.BeginUpdate(ctx, req.Size)
			case "update.write":
				var part []byte
				if part, err = base64.StdEncoding.DecodeString(req.Data); err == nil {
					err = p.WriteUpdate(ctx, part)
				}
			case "update.commit":
				err = p.CommitUpdate(ctx)
			case "update.abort":
				err = p.AbortUpdate(ctx)
			}
		case "set":
			s, ok := h.(InputSetter)
			if !ok {
				err = errors.New("this rig's inputs are its pins: nothing to set")
				break
			}
			err = s.SetInputs(ctx, req.Inputs)
		default:
			r, ok := h.(Requester)
			if !ok {
				err = fmt.Errorf("unknown op %q", req.Op)
				break
			}
			var raw []byte
			if raw, err = r.Request(ctx, line); err == nil {
				if _, err := conn.Write(append(raw, '\n')); err != nil {
					return err
				}
				continue
			}
		}
		if err != nil {
			rep = rigMessage{Error: err.Error()}
		}
		if err := writeLine(conn, rep); err != nil {
			return err
		}
	}
}

// jsonValues converts objects to the protocol's JSON values.
func jsonValues(objs map[string]object.Object) (map[string]any, error) {
	out := make(map[string]any, len(objs))
	for addr, o := range objs {
		v, err := FromObject(o)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", addr, err)
		}
		if d, ok := v.(time.Duration); ok {
			v = (&object.Time{Value: d}).Inspect()
		}
		out[addr] = v
	}
	return out, nil
}

func ms(t time.Duration) *float64 {
	f := float64(t) / float64(time.Millisecond)
	return &f
}

func writeLine(w io.Writer, m rigMessage) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// readLine reads one line into m, and returns the line as it came.
func readLine(r *bufio.Reader, m *rigMessage) ([]byte, error) {
	line, err := readRaw(r)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(line)))
	dec.UseNumber()
	return line, dec.Decode(m)
}

// readRaw reads one line, without its newline.
func readRaw(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		line = append(line, chunk...)
		if len(line) > MaxRigLine {
			return nil, fmt.Errorf("line longer than %d bytes", MaxRigLine)
		}
		if !isPrefix {
			return line, nil
		}
	}
}
