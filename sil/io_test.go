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
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apiarytech/beedance/object"
)

// A fill controller: open the valve below low, close it above high. The
// test passes once the tank has been filled to high and the valve closed.
const tankSource = `
PROGRAM TEST_Fill
VAR_OUTPUT failures : INT; message : STRING; done : BOOL; END_VAR
VAR
	level AT %IW0 : INT;
	full AT %IX0.1 : BOOL;
	valve AT %QX0.0 : BOOL;
	reached : BOOL;
END_VAR
IF level < 20 THEN valve := TRUE; END_IF;
IF level >= 80 THEN valve := FALSE; reached := TRUE; END_IF;
IF full THEN failures := failures + 1; message := 'overflow'; END_IF;
IF reached AND NOT valve THEN done := TRUE; END_IF;
END_PROGRAM
`

// tank is a plant model: the level rises 1 per 10 ms while the valve is
// open, and the full switch closes at 100.
type tank struct {
	mu     sync.Mutex
	level  int
	valve  bool
	begins []string
	points []Point
	ends   int
	failOn string // a method to fail
}

func (k *tank) fail(op string) error {
	if k.failOn == op {
		return errors.New(op + " failed")
	}
	return nil
}

func (k *tank) Begin(_ context.Context, test string, e Engine, points []Point) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.level, k.valve = 0, false
	k.begins = append(k.begins, test+"/"+string(e))
	k.points = points
	return k.fail("begin")
}

func (k *tank) Read(context.Context, time.Duration) (map[string]object.Object, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.valve {
		k.level++
	}
	in := map[string]object.Object{
		"%IW0":   &object.Int{Value: int16(k.level)},
		"%IX0.1": &object.Boolean{Value: k.level >= 100},
	}
	return in, k.fail("read")
}

func (k *tank) Write(_ context.Context, _ time.Duration, out map[string]object.Object) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if v, ok := out["%QX0.0"].(*object.Boolean); ok {
		k.valve = v.Value
	}
	return k.fail("write")
}

func (k *tank) End(context.Context) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.ends++
	return k.fail("end")
}

func TestIOPlantModel(t *testing.T) {
	k := &tank{}
	results, err := Run(context.Background(), tankSource, Options{IO: k, Deterministic: true})
	if err != nil {
		t.Fatal(err)
	}
	r := results[0]
	if !r.Passed {
		t.Fatalf("not passed: %+v", r)
	}
	for _, e := range r.Engines {
		// Level 0 on the first scan, then 1 per scan: 80 at scan 81, which
		// closes the valve and is done.
		if n := len(e.Scans); n != 81 {
			t.Errorf("%s: %d scans, want 81", e.Engine, n)
		}
		if got := e.Scans[len(e.Scans)-1]["%QX0.0"]; got != "FALSE" && got != "false" {
			t.Errorf("%s: valve at the end %q", e.Engine, got)
		}
	}
	if got := strings.Join(k.begins, ","); got != "TEST_Fill/eval,TEST_Fill/vm" {
		t.Errorf("begins %s", got)
	}
	if k.ends != 2 {
		t.Errorf("ends %d, want 2", k.ends)
	}
	want := map[string]string{"%IW0": "INT", "%IX0.1": "BOOL", "%QX0.0": "BOOL"}
	if len(k.points) != len(want) {
		t.Errorf("points %v", k.points)
	}
	for _, p := range k.points {
		if want[p.Address] != p.Type {
			t.Errorf("point %v, want type %s", p, want[p.Address])
		}
	}
}

func TestIOErrors(t *testing.T) {
	for _, op := range []string{"begin", "read", "write", "end"} {
		t.Run(op, func(t *testing.T) {
			k := &tank{failOn: op}
			results, err := Run(context.Background(), tankSource, Options{IO: k, Engines: []Engine{VM, Evaluator}})
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range results[0].Engines {
				if e.Passed || !strings.Contains(e.Err, "io "+op) {
					t.Errorf("%s: passed %v, err %q", e.Engine, e.Passed, e.Err)
				}
			}
			if op != "begin" && k.ends != 2 {
				t.Errorf("ends %d, want 2: End runs after a failed run", k.ends)
			}
		})
	}
}

// An input that is not in the input area is refused.
type writesOutput struct{ tank }

func (w *writesOutput) Read(context.Context, time.Duration) (map[string]object.Object, error) {
	return map[string]object.Object{"%QX0.0": &object.Boolean{Value: true}}, nil
}

func TestIOReadOnlyInputs(t *testing.T) {
	results, err := Run(context.Background(), tankSource, Options{IO: &writesOutput{}, Engines: []Engine{VM}})
	if err != nil {
		t.Fatal(err)
	}
	if e := results[0].Engines[0]; !strings.Contains(e.Err, "not an input") {
		t.Errorf("err %q", e.Err)
	}
}

// Without Deterministic the engines are not compared: a rig's inputs
// differ between runs.
type noisy struct {
	tank
	runs int
}

func (n *noisy) Begin(ctx context.Context, test string, e Engine, p []Point) error {
	n.runs++
	return n.tank.Begin(ctx, test, e, p)
}

func (n *noisy) Read(ctx context.Context, t time.Duration) (map[string]object.Object, error) {
	in, err := n.tank.Read(ctx, t)
	if n.runs == 2 { // the second engine sees the level a step later
		in["%IW0"] = &object.Int{Value: int16(n.level + 1)}
	}
	return in, err
}

func TestIONotCompared(t *testing.T) {
	results, err := Run(context.Background(), tankSource, Options{IO: &noisy{}})
	if err != nil {
		t.Fatal(err)
	}
	if r := results[0]; !r.Passed || r.Mismatch != "" {
		t.Errorf("passed %v, mismatch %q", r.Passed, r.Mismatch)
	}
	results, _ = Run(context.Background(), tankSource, Options{IO: &noisy{}, Deterministic: true})
	if r := results[0]; r.Passed || r.Mismatch == "" {
		t.Errorf("Deterministic: passed %v, mismatch %q", r.Passed, r.Mismatch)
	}
}

func TestIOGoEngine(t *testing.T) {
	if testing.Short() {
		t.Skip("builds Go code")
	}
	if err := GoEngineAvailable(); err != nil {
		t.Skip("the go engine cannot build here:", err)
	}
	k := &tank{}
	results, err := Run(context.Background(), tankSource, Options{IO: k, Deterministic: true,
		Engines: []Engine{Evaluator, VM, Go}, GoTimeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	r := results[0]
	if !r.Passed {
		for _, e := range r.Engines {
			t.Logf("%s: passed %v, %d scans, err %s", e.Engine, e.Passed, len(e.Scans), e.Err)
		}
		t.Fatalf("not passed, mismatch %q", r.Mismatch)
	}
	if got := strings.Join(k.begins, ","); got != "TEST_Fill/eval,TEST_Fill/vm,TEST_Fill/go" {
		t.Errorf("begins %s", got)
	}
	if g := r.Engines[2]; len(g.Scans) != 81 || !strings.EqualFold(g.Scans[80]["%QX0.0"], "false") {
		t.Errorf("go: %d scans, last %v", len(g.Scans), g.Scans[len(g.Scans)-1])
	}
}

func TestRealTime(t *testing.T) {
	src := `
PROGRAM TEST_Wait
VAR_OUTPUT failures : INT; done : BOOL; END_VAR
VAR t : TON; END_VAR
t(IN := TRUE, PT := T#50ms);
done := t.Q;
END_PROGRAM
`
	start := time.Now()
	results, err := Run(context.Background(), src, Options{RealTime: true, Interval: 5 * time.Millisecond, Engines: []Engine{VM}})
	if err != nil {
		t.Fatal(err)
	}
	if !results[0].Passed {
		t.Fatalf("%+v", results[0])
	}
	if took := time.Since(start); took < 50*time.Millisecond {
		t.Errorf("took %v: scans not paced", took)
	}
	if n := len(results[0].Engines[0].Scans); n > 12 {
		t.Errorf("%d scans: the clock is not the wall clock", n)
	}
}

func TestRealTimeCancel(t *testing.T) {
	src := `
PROGRAM TEST_Never
VAR_OUTPUT failures : INT; done : BOOL; END_VAR
END_PROGRAM
`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	results, _ := Run(ctx, src, Options{RealTime: true, Interval: time.Second, Engines: []Engine{VM}})
	if len(results) != 1 || results[0].Passed {
		t.Fatalf("%+v", results)
	}
}

// The rig protocol carries the plant model over TCP.
func TestRig(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	k := &tank{}
	served := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			served <- err
			return
		}
		defer conn.Close()
		served <- ServeRig(context.Background(), conn, k)
	}()
	rig, err := DialRig(context.Background(), "tcp://"+ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(context.Background(), tankSource, Options{IO: rig, Deterministic: true})
	if err != nil {
		t.Fatal(err)
	}
	if r := results[0]; !r.Passed {
		t.Fatalf("%+v", r)
	}
	rig.Close()
	if err := <-served; err != nil {
		t.Errorf("serve: %v", err)
	}
	if k.ends != 2 || len(k.begins) != 2 {
		t.Errorf("begins %v, ends %d", k.begins, k.ends)
	}
	if len(k.points) != 3 || k.points[0].Type == "" {
		t.Errorf("points over the wire %v", k.points)
	}
}

// A rig's error fails the run with its message.
func TestRigError(t *testing.T) {
	c, s := net.Pipe()
	go ServeRig(context.Background(), s, &tank{failOn: "read"})
	results, err := Run(context.Background(), tankSource, Options{IO: NewRig(c), Engines: []Engine{VM}})
	if err != nil {
		t.Fatal(err)
	}
	if e := results[0].Engines[0]; !strings.Contains(e.Err, "rig read: read failed") {
		t.Errorf("err %q", e.Err)
	}
}

// A client that goes away within a run gets End called on the rig.
func TestRigClientGone(t *testing.T) {
	c, s := net.Pipe()
	k := &tank{}
	done := make(chan struct{})
	go func() { ServeRig(context.Background(), s, k); close(done) }()
	rig := NewRig(c)
	if err := rig.Begin(context.Background(), "T", VM, nil); err != nil {
		t.Fatal(err)
	}
	c.Close()
	<-done
	if k.ends != 1 {
		t.Errorf("ends %d, want 1", k.ends)
	}
}

// Request passes a line through, an error reply too.
func TestRigRequest(t *testing.T) {
	c, s := net.Pipe()
	defer c.Close()
	go ServeRig(context.Background(), s, &tank{})
	rig := NewRig(c)
	got, err := rig.Request(context.Background(), []byte(`{"op":"nosuch"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"error"`) || strings.HasSuffix(string(got), "\n") {
		t.Errorf("reply %q", got)
	}
	if err := rig.Begin(context.Background(), "T", VM, nil); err != nil {
		t.Fatalf("a call after it: %v", err)
	}
	// In parts, a gap apart: the same.
	rig.Part, rig.Gap = 3, time.Millisecond
	if _, err := rig.Identify(context.Background()); err == nil || !strings.Contains(err.Error(), "identify") {
		t.Errorf("identify in parts: %v", err)
	}
}

func TestToObject(t *testing.T) {
	for _, c := range []struct {
		typ  string
		v    any
		want string
	}{
		{"BOOL", true, "TRUE"},
		{"INT", float64(-21), "-21"},
		{"SINT", 127, "127"},
		{"LINT", int64(math.MaxInt64), fmt.Sprint(int64(math.MaxInt64))},
		{"ULINT", uint64(math.MaxUint64), fmt.Sprint(uint64(math.MaxUint64))},
		{"WORD", 65535, ""},
		{"REAL", 1.5, ""},
		{"STRING", "hi", "hi"},
		{"TIME", "T#1.5s", "T#1.5s"},
		{"time", 2 * time.Second, "T#2s"},
	} {
		o, err := ToObject(c.typ, c.v)
		if err != nil {
			t.Errorf("%s %v: %v", c.typ, c.v, err)
			continue
		}
		if c.want != "" && !strings.EqualFold(o.Inspect(), c.want) {
			t.Errorf("%s %v: %s, want %s", c.typ, c.v, o.Inspect(), c.want)
		}
		back, err := FromObject(o)
		if err != nil {
			t.Errorf("%s back: %v", c.typ, err)
		}
		if again, err := ToObject(c.typ, back); err != nil || again.Inspect() != o.Inspect() {
			t.Errorf("%s round trip: %v %v", c.typ, again, err)
		}
	}
	for _, c := range []struct {
		typ string
		v   any
	}{
		{"INT", 40000}, {"INT", 2.5}, {"BOOL", 1}, {"USINT", -1}, {"STRUCT", 1}, {"TIME", "soon"},
	} {
		if o, err := ToObject(c.typ, c.v); err == nil {
			t.Errorf("%s %v: %v, want an error", c.typ, c.v, o)
		}
	}
}

// On the go engine with IO, GoTimeout bounds each scan.
func TestIOGoEngineRunaway(t *testing.T) {
	if testing.Short() {
		t.Skip("builds Go code")
	}
	if err := GoEngineAvailable(); err != nil {
		t.Skip("the go engine cannot build here:", err)
	}
	src := `
PROGRAM TEST_Spin
VAR_OUTPUT failures : INT; done : BOOL; END_VAR
VAR x AT %IX0.0 : BOOL; i : DINT; END_VAR
WHILE NOT x DO i := i + 1; END_WHILE;
END_PROGRAM
`
	k := &tank{}
	results, err := Run(context.Background(), src, Options{IO: k, Engines: []Engine{Go}, GoTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if e := results[0].Engines[0]; !strings.Contains(e.Err, "scan 1: no reply after 1s") {
		t.Errorf("err %q", e.Err)
	}
	if k.ends != 1 {
		t.Errorf("ends %d, want 1", k.ends)
	}
}

func TestOpenRigAddresses(t *testing.T) {
	ctx := context.Background()
	for _, addr := range []string{"serial:", "serial:/dev/x?speed=9600", "serial:/dev/x?baud=0",
		"serial:/dev/x?dtr=yes", "serial:/dev/x?baud=9600&rts=", "serial:?baud=9600"} {
		if _, err := OpenRig(ctx, addr); err == nil {
			t.Errorf("%q accepted", addr)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	rig, err := OpenRig(ctx, "tcp://"+ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	rig.Close()
}

// A rig that stops answering fails the run, on a connection with
// deadlines and on one without.
func TestRigTimeout(t *testing.T) {
	for name, wrap := range map[string]func(net.Conn) io.ReadWriteCloser{
		"deadlines":    func(c net.Conn) io.ReadWriteCloser { return c },
		"no deadlines": func(c net.Conn) io.ReadWriteCloser { return struct{ io.ReadWriteCloser }{c} },
	} {
		t.Run(name, func(t *testing.T) {
			c, s := net.Pipe()
			defer s.Close()
			go io.Copy(io.Discard, s) // a rig that reads and never answers
			rig := NewRig(wrap(c))
			rig.Timeout = 50 * time.Millisecond
			start := time.Now()
			err := rig.Begin(context.Background(), "T", VM, nil)
			if err == nil || time.Since(start) > 2*time.Second {
				t.Fatalf("err %v after %v", err, time.Since(start))
			}
		})
	}
}

// identifiedTank is a rig that says what it runs on.
type identifiedTank struct{ tank }

func (*identifiedTank) Identify(context.Context) (Identity, error) {
	return Identity{Serial: "e66038b7135f2b2c", Model: "RP2040", Firmware: "v1.2.0"}, nil
}

// identify is answered in a run or out of one, and refused by a rig that
// cannot say what it runs on.
func TestRigIdentify(t *testing.T) {
	ctx := context.Background()
	want := Identity{Serial: "e66038b7135f2b2c", Model: "RP2040", Firmware: "v1.2.0"}

	c, s := net.Pipe()
	defer c.Close()
	go ServeRig(ctx, s, &identifiedTank{})
	rig := NewRig(c)
	if got, err := rig.Identify(ctx); err != nil || got != want {
		t.Fatalf("before a run: %+v, %v", got, err)
	}
	if err := rig.Begin(ctx, "TEST_Fill", VM, []Point{{Address: "%IW0", Type: "INT"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := rig.Identify(ctx); err != nil || got != want {
		t.Fatalf("in a run: %+v, %v", got, err)
	}
	if err := rig.End(ctx); err != nil {
		t.Fatal(err)
	}

	c2, s2 := net.Pipe()
	defer c2.Close()
	go ServeRig(ctx, s2, &tank{})
	if _, err := NewRig(c2).Identify(ctx); err == nil || !strings.Contains(err.Error(), "does not identify") {
		t.Errorf("a rig without Identify: %v", err)
	}
}

// A bridge passes the ops it has no case for to a rig that is itself a
// connection to a board (a Requester, as Rig is), and sends back the
// board's reply as it came, its errors too: a firmware's own ops (a
// controller's mem) reach the board. A rig that is not a Requester
// refuses them.
func TestRigPassThrough(t *testing.T) {
	ctx := context.Background()
	// The board: answers mem, refuses anything else as embedded/rig does.
	b, board := net.Pipe()
	defer b.Close()
	go func() {
		in := bufio.NewReader(board)
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			reply := `{"error":"unknown op \"zzz\""}`
			if strings.Contains(line, `"mem"`) {
				reply = `{"heap_inuse":50096,"heap_sys":116058,"slot":32768}`
			}
			board.Write([]byte(reply + "\n"))
		}
	}()
	c, s := net.Pipe()
	defer c.Close()
	go ServeRig(ctx, s, NewRig(b))
	page := NewRig(c)
	for _, tc := range []struct{ req, want string }{
		{`{"op":"mem"}`, `{"heap_inuse":50096,"heap_sys":116058,"slot":32768}`},
		{`{"op":"zzz","data":"x"}`, `{"error":"unknown op \"zzz\""}`},
	} {
		got, err := page.Request(ctx, []byte(tc.req))
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: %s, %v; want %s", tc.req, got, err, tc.want)
		}
	}

	c2, s2 := net.Pipe()
	defer c2.Close()
	go ServeRig(ctx, s2, &tank{})
	got, err := NewRig(c2).Request(ctx, []byte(`{"op":"mem"}`))
	if err != nil || !strings.Contains(string(got), `unknown op \"mem\"`) {
		t.Errorf("a rig that is not a Requester: %s, %v", got, err)
	}
}

// controllerIO is a rig that runs a program: Programmable and an
// InputSetter, as embedded/rig's controller is.
type controllerIO struct {
	tank
	size  int
	got   []byte
	kept  [][]byte
	in    map[string]any
	began bool
}

func (c *controllerIO) Identify(context.Context) (Identity, error) {
	return Identity{Serial: "0001", Model: "esp32", Download: true}, nil
}

func (c *controllerIO) Status(context.Context) (any, error) {
	return map[string]any{"slot": len(c.kept) - 1, "scans": 7, "inputs": c.in}, nil
}

func (c *controllerIO) BeginUpdate(_ context.Context, size int) error {
	if size < 12 {
		return errors.New("size")
	}
	c.size, c.got, c.began = size, nil, true
	return nil
}

func (c *controllerIO) WriteUpdate(_ context.Context, part []byte) error {
	if !c.began {
		return errors.New("no update")
	}
	c.got = append(c.got, part...)
	return nil
}

func (c *controllerIO) CommitUpdate(context.Context) error {
	if len(c.got) != c.size {
		return errors.New("size")
	}
	c.kept = append(c.kept, c.got)
	c.began = false
	return nil
}

func (c *controllerIO) AbortUpdate(context.Context) error { c.began = false; return nil }

func (c *controllerIO) SetInputs(_ context.Context, in map[string]any) error {
	if c.in == nil {
		c.in = map[string]any{}
	}
	for k, v := range in {
		c.in[k] = v
	}
	return nil
}

func TestRigDownload(t *testing.T) {
	ctx := context.Background()
	host, dev := net.Pipe()
	ctl := &controllerIO{}
	go ServeRig(ctx, dev, ctl)
	r := NewRig(host)
	defer host.Close()

	id, err := r.Identify(ctx)
	if err != nil || !id.Download || id.Model != "esp32" {
		t.Fatalf("identify %+v, %v", id, err)
	}
	image := make([]byte, 1000)
	for i := range image {
		image[i] = byte(i)
	}
	if err := r.Download(ctx, image, 300); err != nil {
		t.Fatal(err)
	}
	if len(ctl.kept) != 1 || !bytes.Equal(ctl.kept[0], image) {
		t.Fatalf("kept %d images", len(ctl.kept))
	}
	if err := r.Download(ctx, image[:4], 300); err == nil || !strings.Contains(err.Error(), "size") {
		t.Fatalf("a short image: %v", err)
	}
	if err := r.SetInputs(ctx, map[string]any{"%IX0.0": true}); err != nil {
		t.Fatal(err)
	}
	st, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := st.(map[string]any)
	if fmt.Sprint(m["slot"]) != "0" || m["inputs"].(map[string]any)["%IX0.0"] != true {
		t.Fatalf("status %v", st)
	}

	// A plain rig refuses the program ops.
	host2, dev2 := net.Pipe()
	go ServeRig(ctx, dev2, &tank{})
	r2 := NewRig(host2)
	defer host2.Close()
	if err := r2.BeginUpdate(ctx, 100); err == nil || !strings.Contains(err.Error(), "runs no program") {
		t.Fatalf("plain rig update: %v", err)
	}
	if err := r2.SetInputs(ctx, nil); err == nil || !strings.Contains(err.Error(), "nothing to set") {
		t.Fatalf("plain rig set: %v", err)
	}
}

func TestParseSerial(t *testing.T) {
	on, off := true, false
	for _, c := range []struct {
		rest     string
		path     string
		baud     int
		dtr, rts *bool
	}{
		{"COM3", "COM3", DefaultBaud, nil, nil},
		{"//dev/ttyUSB0?baud=9600", "dev/ttyUSB0", 9600, nil, nil},
		{"COM3?baud=115200&dtr=off", "COM3", 115200, &off, nil},
		{"COM3?dtr=off&rts=off", "COM3", DefaultBaud, &off, &off},
		{"/dev/ttyACM0?rts=on&baud=57600&dtr=on", "/dev/ttyACM0", 57600, &on, &on},
	} {
		path, baud, l, err := parseSerial(c.rest)
		if err != nil {
			t.Errorf("%q: %v", c.rest, err)
			continue
		}
		same := func(a, b *bool) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
		if path != c.path || baud != c.baud || !same(l.dtr, c.dtr) || !same(l.rts, c.rts) {
			t.Errorf("%q: %q %d dtr %v rts %v", c.rest, path, baud, l.dtr, l.rts)
		}
	}
}
