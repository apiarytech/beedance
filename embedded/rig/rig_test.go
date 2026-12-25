/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package rig

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/apiarytech/beedance/compiler"
	"github.com/apiarytech/beedance/embedded/harden"
	"github.com/apiarytech/beedance/lexer"
	"github.com/apiarytech/beedance/object"
	"github.com/apiarytech/beedance/parser"
	_ "github.com/apiarytech/beedance/stdlib"
)

const golden = `PROGRAM Golden
VAR n : DINT; END_VAR
n := n + 1;
END_PROGRAM`

const lamp = `PROGRAM Lamp
VAR
    button AT %IX0.0 : BOOL;
    lamp AT %QX0.1 : BOOL;
    level AT %IW0 : INT;
    scans : DINT;
END_VAR
lamp := button;
scans := scans + 1;
END_PROGRAM`

// bad faults on its sixth scan: a division by zero.
const bad = `PROGRAM Bad
VAR n : INT; z : INT; q : INT; END_VAR
n := n + 1;
IF n > 5 THEN q := n / z; END_IF;
END_PROGRAM`

func compile(t *testing.T, src string) harden.Image {
	t.Helper()
	object.FinalizeBuiltins()
	p := parser.New(lexer.New(src))
	prog := p.ParseProgram()
	if errs := p.Errors(); len(errs) > 0 {
		t.Fatal(errs)
	}
	name := strings.Fields(src)[1]
	cp, err := compiler.NewCompilerWithBuiltins(object.Builtins).CompileProgramUnit(prog, name)
	if err != nil {
		t.Fatal(err)
	}
	return harden.ImageOf(cp)
}

func encode(t *testing.T, src string) []byte {
	t.Helper()
	b, err := harden.EncodeImage(compile(t, src))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// newController is a virtual ESP32 running the golden counter, with two
// slots, its scans a millisecond apart and a short trial.
func newController(t *testing.T) (*Controller, *Virtual) {
	t.Helper()
	board, v := NewVirtual("esp32", "24:6F:28:00:00:01")
	board.Firmware = "test"
	plc := &harden.PLC{
		Golden:         func() harden.Image { return compile(t, golden) },
		GoldenChecksum: compile(t, golden).Checksum(),
		Interval:       time.Millisecond,
		Images:         &harden.MemImageStore{Size: 1 << 16},
		TrialScans:     20,
		Restarts:       -1,
	}
	c := New(board, plc)
	c.HostTimeout = 50 * time.Millisecond
	go func() { c.Stopped(plc.Run(0, c.OnScan)) }()
	return c, v
}

// call sends one request and decodes the reply into out.
func call(t *testing.T, c *Controller, req string, out any) {
	t.Helper()
	rep := c.Handle([]byte(req))
	var e message
	if json.Unmarshal(rep, &e) == nil && e.Error != "" {
		t.Fatalf("%s: %s", req, e.Error)
	}
	if out != nil {
		if err := json.Unmarshal(rep, out); err != nil {
			t.Fatal(err)
		}
	}
}

func fails(t *testing.T, c *Controller, req, want string) {
	t.Helper()
	var e message
	if err := json.Unmarshal(c.Handle([]byte(req)), &e); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.Error, want) {
		t.Fatalf("%s: error %q, want %q", req, e.Error, want)
	}
}

// download sends an image in parts and commits it.
func download(t *testing.T, c *Controller, image []byte, part int) {
	t.Helper()
	call(t, c, fmt.Sprintf(`{"op":"update.begin","size":%d}`, len(image)), nil)
	for len(image) > 0 {
		n := min(part, len(image))
		call(t, c, fmt.Sprintf(`{"op":"update.write","data":%q}`, base64.StdEncoding.EncodeToString(image[:n])), nil)
		image = image[n:]
	}
	call(t, c, `{"op":"update.commit"}`, nil)
}

// until polls status until f holds, or fails.
func until(t *testing.T, c *Controller, what string, f func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var rep message
		call(t, c, `{"op":"status"}`, &rep)
		if rep.Status == nil {
			t.Fatal("no status in the reply")
		}
		if f(*rep.Status) {
			return *rep.Status
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 5 s; status %+v", what, *rep.Status)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDownloadRunsOnThePins(t *testing.T) {
	c, v := newController(t)
	var rep message
	call(t, c, `{"op":"identify"}`, &rep)
	id := *rep.Identity
	if id.Serial != "24:6F:28:00:00:01" || id.Model != "esp32" || id.Firmware != "test" || !id.Download {
		t.Fatalf("identity %+v", id)
	}
	s := until(t, c, "the golden program scans", func(s Status) bool { return s.Scans > 5 })
	if s.Slot != -1 || s.Trial || !s.Running || s.Checksum != compile(t, golden).Checksum() {
		t.Fatalf("status %+v", s)
	}

	image := encode(t, lamp)
	download(t, c, image, 100)
	s = until(t, c, "the lamp program kept", func(s Status) bool { return s.Slot >= 0 && !s.Trial })
	if s.Checksum != compile(t, lamp).Checksum() || s.Rollbacks != 0 {
		t.Fatalf("status %+v", s)
	}
	if s.Outputs["%QX0.1"] != false || s.Inputs["%IX0.0"] != false || s.Inputs["%IW0"] != float64(2048) {
		t.Fatalf("I/O %v %v", s.Inputs, s.Outputs)
	}

	// The button pressed: the lamp follows, on the pin and in status. set
	// applies one input at a time and a scan can fall between the two, so
	// the status waited for has both: the lamp lit and the analog read.
	call(t, c, `{"op":"set","inputs":{"%IX0.0":true,"%IW0":1000}}`, nil)
	s = until(t, c, "the lamp lit and the analog read", func(s Status) bool {
		return s.Outputs["%QX0.1"] == true && s.Inputs["%IW0"] == float64(1000)
	})
	if !v.Output(1) {
		t.Fatalf("pin %v, status %+v", v.Output(1), s)
	}
	fails(t, c, `{"op":"set","inputs":{"%QX0.0":true}}`, "not an input")
	fails(t, c, `{"op":"update.begin","size":10}`, "size")
}

func TestFaultOnTrialRollsBack(t *testing.T) {
	c, _ := newController(t)
	download(t, c, encode(t, lamp), 4096)
	until(t, c, "the lamp program kept", func(s Status) bool { return s.Slot >= 0 && !s.Trial })

	download(t, c, encode(t, bad), 4096)
	s := until(t, c, "the bad program rolled back", func(s Status) bool { return s.Rollbacks == 1 && !s.Trial })
	if s.Checksum != compile(t, lamp).Checksum() || !strings.Contains(s.RollbackErr, "zero") || !s.Running {
		t.Fatalf("status %+v", s)
	}
	// The program before runs on, and takes the next download.
	download(t, c, encode(t, lamp), 4096)
	until(t, c, "kept again", func(s Status) bool { return s.Slot >= 0 && !s.Trial && s.Rollbacks == 1 })
}

func TestUpdateRefusals(t *testing.T) {
	c, _ := newController(t)
	fails(t, c, `{"op":"update.write","data":"AAAA"}`, "no update")
	fails(t, c, `{"op":"update.commit"}`, "no update")
	image := encode(t, lamp)
	call(t, c, fmt.Sprintf(`{"op":"update.begin","size":%d}`, len(image)), nil)
	s := until(t, c, "updating", func(s Status) bool { return s.Updating })
	fails(t, c, `{"op":"update.commit"}`, "size")
	call(t, c, `{"op":"update.abort"}`, nil)
	s = until(t, c, "aborted", func(s Status) bool { return !s.Updating })
	if s.Slot != -1 {
		t.Fatalf("status %+v", s)
	}
	fails(t, c, `{"op":"update.write","data":"not base64!"}`, "illegal base64")
	fails(t, c, `{"op":"nothing"}`, "unknown op")
	fails(t, c, `not json`, "not a rig protocol request")
}

func TestRigAlone(t *testing.T) {
	board, v := NewVirtual("pico", "")
	c := New(board, nil)
	c.HostTimeout = 30 * time.Millisecond
	var idRep message
	call(t, c, `{"op":"identify"}`, &idRep)
	id := *idRep.Identity
	if id.Download || id.Model != "pico" || id.Serial != "" {
		t.Fatalf("identity %+v", id)
	}
	fails(t, c, `{"op":"update.begin","size":100}`, "runs no program")
	fails(t, c, `{"op":"read"}`, "begin first")
	fails(t, c, `{"op":"begin","points":[{"address":"%IX0.0","type":"INT"}]}`, "BOOL, not INT")
	fails(t, c, `{"op":"begin","points":[{"address":"%QX1.0","type":"BOOL"}]}`, "not wired")
	call(t, c, `{"op":"begin","test":"T","points":[{"address":"%IX0.0","type":"BOOL"},{"address":"%QX0.0","type":"BOOL"},{"address":"%IW1","type":"UINT"}]}`, nil)
	call(t, c, `{"op":"write","outputs":{"%QX0.0":true}}`, nil)
	var rep message
	call(t, c, `{"op":"read"}`, &rep)
	if rep.Inputs["%IX0.0"] != true || rep.Inputs["%IW1"] != float64(2048) || !v.Output(0) {
		t.Fatalf("inputs %v", rep.Inputs)
	}
	fails(t, c, `{"op":"write","outputs":{"%QX0.0":1}}`, "not a BOOL")
	var sRep message
	call(t, c, `{"op":"status"}`, &sRep)
	if s := sRep.Status; s.Running || s.Slot != -1 {
		t.Fatalf("status %+v", s)
	}
	// The host says nothing: the outputs go safe, and the run is over.
	time.Sleep(60 * time.Millisecond)
	c.Tick()
	if v.Output(0) {
		t.Fatal("output still on after the host timeout")
	}
	fails(t, c, `{"op":"read"}`, "said nothing")
	call(t, c, `{"op":"begin","test":"T","points":[]}`, nil)
	call(t, c, `{"op":"end"}`, nil)
}

// A run of the host's keeps the program from the pins; end gives them back.
func TestRunHasThePins(t *testing.T) {
	c, v := newController(t)
	download(t, c, encode(t, lamp), 4096)
	until(t, c, "kept", func(s Status) bool { return s.Slot >= 0 && !s.Trial })
	call(t, c, `{"op":"begin","test":"T","points":[{"address":"%QX0.1","type":"BOOL"}]}`, nil)
	call(t, c, `{"op":"write","outputs":{"%QX0.1":true}}`, nil)
	time.Sleep(20 * time.Millisecond)
	if !v.Output(1) {
		t.Fatal("the program drove the pin during the host's run")
	}
	call(t, c, `{"op":"end"}`, nil)
	until(t, c, "the program has the pins back", func(s Status) bool { return s.Outputs["%QX0.1"] == false && !v.Output(1) })
}

func TestServe(t *testing.T) {
	c, _ := newController(t)
	host, dev := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- c.Serve(context.Background(), dev) }()
	host.SetDeadline(time.Now().Add(5 * time.Second))
	send := func(req string) map[string]any {
		if _, err := host.Write([]byte(req + "\n")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 1<<16)
		n, err := host.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(buf[:n], &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m, _ := send(`{"op":"identify"}`)["identity"].(map[string]any); m["model"] != "esp32" || m["download"] != true {
		t.Fatalf("identify %v", m)
	}
	if m := send(`{"op":"begin","test":"T","points":[{"address":"%QX0.0","type":"BOOL"}]}`); m["error"] != nil {
		t.Fatalf("begin %v", m)
	}
	if m := send(`{"op":"write","outputs":{"%QX0.0":true}}`); m["error"] != nil {
		t.Fatalf("write %v", m)
	}
	host.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// The host went away within its run: the run ended, the outputs safe.
	fails(t, c, `{"op":"read"}`, "begin first")
}

// The firmware's own ops come first, and status carries its licence.
func TestFirmwareOps(t *testing.T) {
	board, _ := NewVirtual("pico", "")
	c := New(board, nil)
	var got string
	c.Ops = map[string]func([]byte) (any, error){
		"licence": func(req []byte) (any, error) { got = string(req); return nil, nil },
		"ticket":  func([]byte) (any, error) { return map[string]any{"days": 3}, nil },
		"status":  func([]byte) (any, error) { return nil, errors.New("mine") },
	}
	c.LicenceStatus = func() any { return map[string]any{"licensed": true} }
	call(t, c, `{"op":"licence","data":"AA=="}`, nil)
	if got != `{"op":"licence","data":"AA=="}` {
		t.Fatalf("licence got %q", got)
	}
	var m map[string]any
	call(t, c, `{"op":"ticket"}`, &m)
	if m["days"] != float64(3) {
		t.Fatalf("ticket %v", m)
	}
	fails(t, c, `{"op":"status"}`, "mine")
	delete(c.Ops, "status")
	var rep message
	call(t, c, `{"op":"status"}`, &rep)
	if l, _ := rep.Status.Licence.(map[string]any); l["licensed"] != true {
		t.Fatalf("status %+v", rep.Status)
	}
}

func TestTrace(t *testing.T) {
	img := base64.StdEncoding.EncodeToString(encode(t, lamp))
	req := fmt.Sprintf(`{"op":"trace","data":%q,"scans":4,"interval_us":10000,"set":{"2":{"%%IX0.0":true,"%%IW0":7}},"addresses":["%%QX0.1","%%IW0"]}`, img)
	var alone, running message
	// A board with no program, and one whose program runs: the same trace.
	board, _ := NewVirtual("esp32", "24:6F:28:00:00:02")
	call(t, New(board, nil), req, &alone)
	c, _ := newController(t)
	until(t, c, "scans", func(s Status) bool { return s.Scans > 2 })
	call(t, c, req, &running)
	if len(alone.Trace) != 4 || len(running.Trace) != 4 {
		t.Fatalf("traces of %d and %d scans", len(alone.Trace), len(running.Trace))
	}
	// A scan's values are left out when they are the scan before's.
	if alone.Trace[2].Values != nil || alone.Trace[1].Values == nil {
		t.Errorf("values sent: %+v", alone.Trace)
	}
	ExpandTrace(alone.Trace)
	ExpandTrace(running.Trace)
	for i := range alone.Trace {
		a, r := alone.Trace[i], running.Trace[i]
		if a.Sum != r.Sum || fmt.Sprint(a.Values) != fmt.Sprint(r.Values) {
			t.Errorf("scan %d: %+v and %+v", i+1, a, r)
		}
		want := "[false 0]"
		if i >= 1 {
			want = "[true 7]"
		}
		if got := fmt.Sprint(a.Values); got != want {
			t.Errorf("scan %d: %s, want %s", i+1, got, want)
		}
	}
	// A window: scans 3 and 4 alone, the same as the whole trace's.
	var window message
	call(t, c, strings.Replace(req, `"scans":4`, `"scans":4,"from":3`, 1), &window)
	ExpandTrace(window.Trace)
	if len(window.Trace) != 2 || window.Trace[0].Sum != alone.Trace[2].Sum || fmt.Sprint(window.Trace[1].Values) != fmt.Sprint(alone.Trace[3].Values) {
		t.Errorf("the window: %+v", window.Trace)
	}
	// The program it runs still counts: its variables were not the trace's.
	until(t, c, "more scans", func(s Status) bool { return s.Scans > 10 })
	fails(t, c, `{"op":"trace","data":"AAAA","scans":1}`, "not a sound program image")
	fails(t, c, fmt.Sprintf(`{"op":"trace","data":%q,"scans":0}`, img), "1 to 1000 scans")
	fails(t, c, fmt.Sprintf(`{"op":"trace","data":%q,"scans":3,"set":{"2":{"%%IX0.0":5}}}`, img), "scan 2: %IX0.0")
}

// An image too long for one line is sent in parts as an update and traced
// staged: the same trace as sent whole, and the update is left as it was,
// to abort; the program that runs is not changed.
func TestTraceStaged(t *testing.T) {
	image := encode(t, lamp)
	whole := fmt.Sprintf(`{"op":"trace","data":%q,"scans":4,"interval_us":10000,"set":{"2":{"%%IX0.0":true,"%%IW0":7}},"addresses":["%%QX0.1","%%IW0"]}`, base64.StdEncoding.EncodeToString(image))
	staged := `{"op":"trace","staged":true,"scans":4,"interval_us":10000,"set":{"2":{"%IX0.0":true,"%IW0":7}},"addresses":["%QX0.1","%IW0"]}`
	c, _ := newController(t)
	until(t, c, "scans", func(s Status) bool { return s.Scans > 2 })
	fails(t, c, staged, "no update")
	var a, b message
	call(t, c, whole, &a)
	call(t, c, fmt.Sprintf(`{"op":"update.begin","size":%d}`, len(image)), nil)
	call(t, c, fmt.Sprintf(`{"op":"update.write","data":%q}`, base64.StdEncoding.EncodeToString(image[:20])), nil)
	fails(t, c, staged, "size")
	call(t, c, fmt.Sprintf(`{"op":"update.write","data":%q}`, base64.StdEncoding.EncodeToString(image[20:])), nil)
	fails(t, c, whole, "download is under way") // a whole one waits
	call(t, c, staged, &b)
	call(t, c, staged, &b) // twice: the update is still there
	ExpandTrace(a.Trace)
	ExpandTrace(b.Trace)
	if len(a.Trace) != 4 || len(b.Trace) != 4 {
		t.Fatalf("traces of %d and %d scans", len(a.Trace), len(b.Trace))
	}
	for i := range a.Trace {
		if a.Trace[i].Sum != b.Trace[i].Sum || fmt.Sprint(a.Trace[i].Values) != fmt.Sprint(b.Trace[i].Values) {
			t.Errorf("scan %d: %+v whole, %+v staged", i+1, a.Trace[i], b.Trace[i])
		}
	}
	call(t, c, `{"op":"update.abort"}`, nil)
	fails(t, c, staged, "no update")
	var st message
	call(t, c, `{"op":"status"}`, &st)
	if st.Status == nil || st.Status.Checksum != compile(t, golden).Checksum() {
		t.Errorf("the program that runs changed: %+v", st.Status)
	}
	until(t, c, "scans after", func(s Status) bool { return s.Scans > 10 })
}

// JSON has no NaN or infinity: a status or trace with one still encodes.
func TestPlainNonFinite(t *testing.T) {
	for _, c := range []struct {
		v    object.Object
		want any
	}{
		{&object.LReal{Value: math.Inf(1)}, "+Inf"},
		{&object.Real{Value: math.Inf(-1)}, "-Inf"},
		{&object.LReal{Value: math.NaN()}, "NaN"},
		{&object.Real{Value: 1.5}, 1.5},
	} {
		if got := plain(c.v); got != c.want {
			t.Errorf("%s: %v, want %v", c.v.Inspect(), got, c.want)
		}
	}
}

// A trace's reply is encoded by hand (tracejson.go): each value as
// package json would encode it.
func TestAppendPlainIsJSON(t *testing.T) {
	values := []object.Object{
		&object.Boolean{Value: true}, &object.Boolean{Value: false},
		&object.SInt{Value: -128}, &object.Int{Value: -32768}, &object.DInt{Value: 2147483647},
		&object.LInt{Value: math.MinInt64}, &object.USInt{Value: 255}, &object.UInt{Value: 65535},
		&object.UDInt{Value: 4294967295}, &object.ULInt{Value: math.MaxUint64},
		&object.Byte{Value: 0xFF}, &object.Word{Value: 0xBEEF}, &object.DWord{Value: 1}, &object.LWord{Value: 0},
		&object.Real{Value: 1.5}, &object.Real{Value: 0.1}, &object.Real{Value: -0.000125}, &object.Real{Value: 1e-7},
		&object.LReal{Value: 1e21}, &object.LReal{Value: 3.14159265358979}, &object.LReal{Value: 0},
		&object.LReal{Value: math.NaN()}, &object.Real{Value: math.Inf(-1)},
		&object.String{Value: `say "hi" \ tab	nl
<a>&b é ` + "\x01\xff"},
		&object.Time{Value: 1500 * time.Millisecond},
		nil,
	}
	for _, v := range values {
		want, err := json.Marshal(plain(v))
		if err != nil {
			t.Fatal(err)
		}
		got := appendPlain(nil, plain(v))
		var w, g any
		if err := json.Unmarshal(want, &w); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(got, &g); err != nil {
			t.Fatalf("%v: %s is not JSON: %v", v, got, err)
		}
		if fmt.Sprint(w) != fmt.Sprint(g) {
			t.Errorf("%v: %s, package json %s", v, got, want)
		}
		if _, isString := plain(v).(string); !isString && string(got) != string(want) {
			t.Errorf("%v: %s, package json %s", v, got, want)
		}
	}
}

// A trace's reply is the message package json would encode: the scans,
// and an error after them.
func TestTraceReplyIsAMessage(t *testing.T) {
	img := base64.StdEncoding.EncodeToString(encode(t, lamp))
	board, _ := NewVirtual("esp32", "24:6F:28:00:00:02")
	c := New(board, nil)
	for _, tc := range []struct{ req, want string }{
		{fmt.Sprintf(`{"op":"trace","data":%q,"scans":3,"interval_us":10000,"set":{"2":{"%%IX0.0":true}},"addresses":["%%QX0.1"]}`, img), `"trace":[`},
		{fmt.Sprintf(`{"op":"trace","data":%q,"scans":3,"set":{"2":{"%%IX0.0":5}},"addresses":["%%QX0.1"]}`, img), `"error":"scan 2: %IX0.0`},
		{`{"op":"trace","data":"AAAA","scans":1}`, `{"error":"`},
	} {
		rep := c.Handle([]byte(tc.req))
		var m message
		if err := json.Unmarshal(rep, &m); err != nil {
			t.Fatalf("%s is not JSON: %v", rep, err)
		}
		if !strings.Contains(string(rep), tc.want) || rep[len(rep)-1] != '\n' {
			t.Errorf("%s, want %s in it", rep, tc.want)
		}
	}
}

// A trace's request is read by hand (tracereq.go): as package json reads
// it into a traceRequest, its Set as a list, or refused where package
// json refuses it.
func TestParseTraceRequestIsJSON(t *testing.T) {
	for _, line := range []string{
		`{"op":"trace","data":"QkRJ\/MQ==","scans":168,"interval_us":10000,"set":{"2":{"%IX0.0":true,"%IW0":21.5},"10":{"%IX0.1":false}},"addresses":["%IX0.0","%QW0"],"slots":[0,3]}`,
		` { "Scans" : 5 , "FROM":2, "set": null, "addresses": [], "slots": null } `,
		`{"scans":3,"set":{"2":{"%IX0.0":"x","%IX0.1":null,"%IX0.2":1e3,"%IX0.3":-0.5}}}`,
		`{"scans":3,"extra":{"a":[1,{"b":"c\"d"}],"e":true},"addresses":["%QX\u0030.0"]}`,
		`{"scans":1.5}`,
		`{"scans":"3"}`,
		`{"scans":3,"set":{"x":{}}}`,
		`{"scans":3`,
		`{"scans":3}x`,
		`[]`,
	} {
		var want traceRequest
		werr := json.Unmarshal([]byte(line), &want)
		got, gerr := parseTraceRequest([]byte(line))
		if (werr == nil) != (gerr == nil) {
			t.Errorf("%s: error %v, package json %v", line, gerr, werr)
			continue
		}
		if werr != nil {
			continue
		}
		// The inputs come as a list: as Set, a map a scan, they are the
		// same.
		var set map[int]map[string]any
		if got.inputs != nil {
			set = map[int]map[string]any{}
			for _, in := range got.inputs {
				if set[in.scan] == nil {
					set[in.scan] = map[string]any{}
				}
				set[in.scan][in.addr] = in.value
			}
		}
		for n, in := range want.Set {
			if len(in) == 0 {
				delete(want.Set, n) // a scan with no inputs sets none
			}
		}
		if len(want.Set) == 0 && set == nil {
			want.Set = nil
		}
		wantSet := want.Set
		got.inputs, want.Set = nil, nil
		if fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) || fmt.Sprint(set) != fmt.Sprint(wantSet) {
			t.Errorf("%s:\n got %#v %v\nwant %#v %v", line, got, set, want, wantSet)
		}
	}
}

// Every trace runs on the controller's one stack, made by the first, and
// traces alike.
func TestTraceReusesStack(t *testing.T) {
	img := base64.StdEncoding.EncodeToString(encode(t, lamp))
	req := fmt.Sprintf(`{"op":"trace","data":%q,"scans":4,"interval_us":10000,"set":{"2":{"%%IX0.0":true}},"addresses":["%%QX0.1"]}`, img)
	board, _ := NewVirtual("esp32", "24:6F:28:00:00:03")
	c := New(board, nil)
	var first message
	call(t, c, req, &first)
	if len(c.traceStack) == 0 {
		t.Fatal("no stack kept")
	}
	stack := &c.traceStack[0]
	for i := range 3 {
		var again message
		call(t, c, req, &again)
		if &c.traceStack[0] != stack {
			t.Fatalf("trace %d: a new stack", i+2)
		}
		if fmt.Sprint(again.Trace) != fmt.Sprint(first.Trace) {
			t.Fatalf("trace %d: %+v, want %+v", i+2, again.Trace, first.Trace)
		}
	}
}

// With a ReplyBuffer, a trace decodes its image and builds its reply in
// it, and the reply is the one a controller without one gives.
func TestTraceReplyBuffer(t *testing.T) {
	img := base64.StdEncoding.EncodeToString(encode(t, lamp))
	req := []byte(fmt.Sprintf(`{"op":"trace","data":%q,"scans":4,"interval_us":10000,"set":{"2":{"%%IX0.0":true}},"addresses":["%%QX0.1"]}`, img))
	board, _ := NewVirtual("esp32", "24:6F:28:00:00:04")
	want := string(New(board, nil).Handle(req))
	c := New(board, nil)
	c.ReplyBuffer = make([]byte, 0, 4096)
	start := &c.ReplyBuffer[:1][0]
	for i := range 3 {
		got := c.Handle(req)
		if string(got) != want {
			t.Fatalf("trace %d: %s, want %s", i+1, got, want)
		}
		if &got[0] != start {
			t.Fatalf("trace %d: the reply is not in the buffer", i+1)
		}
	}
	// A buffer too short for the image (decoded into it past the reply's
	// start) or the reply grows, and gives the same reply.
	c.ReplyBuffer = make([]byte, 0, 32)
	for i := range 2 {
		if got := c.Handle(req); string(got) != want {
			t.Fatalf("short buffer, trace %d: %s, want %s", i+1, got, want)
		}
	}
}

// A trace that clears the stack when done gives the same reply (on the
// host harden.ClearStack does nothing; under TinyGo it zeroes the stack).
func TestTraceClearStack(t *testing.T) {
	img := base64.StdEncoding.EncodeToString(encode(t, lamp))
	req := []byte(fmt.Sprintf(`{"op":"trace","data":%q,"scans":4,"interval_us":10000,"set":{"2":{"%%IX0.0":true}},"addresses":["%%QX0.1"]}`, img))
	board, _ := NewVirtual("esp32", "24:6F:28:00:00:05")
	want := string(New(board, nil).Handle(req))
	c := New(board, nil)
	c.ClearStack = 4 << 10
	for i := range 2 {
		if got := c.Handle(req); string(got) != want {
			t.Fatalf("trace %d: %s, want %s", i+1, got, want)
		}
	}
}

// atImages is a MemImageStore that is also a harden.ImageReaderAt, and
// counts the whole slots read.
type atImages struct {
	*harden.MemImageStore
	whole int
}

func (a *atImages) ReadImage(i int) ([]byte, error) {
	a.whole++
	return a.MemImageStore.ReadImage(i)
}

func (a *atImages) ReadImageAt(i int, p []byte, off int) error {
	for k := range p {
		p[k] = 0xFF
		if off+k < len(a.Slots[i]) {
			p[k] = a.Slots[i][off+k]
		}
	}
	return nil
}

// A staged trace on a PLC with an ImageBuffer reads the update into it,
// not a whole slot, and traces as the image sent whole does: with the
// buffer as long as the image needs, and too short (it grows).
func TestTraceStagedImageBuffer(t *testing.T) {
	image := encode(t, lamp)
	whole := fmt.Sprintf(`{"op":"trace","data":%q,"scans":4,"interval_us":10000,"set":{"2":{"%%IX0.0":true}},"addresses":["%%QX0.1"]}`, base64.StdEncoding.EncodeToString(image))
	staged := `{"op":"trace","staged":true,"scans":4,"interval_us":10000,"set":{"2":{"%IX0.0":true}},"addresses":["%QX0.1"]}`
	for _, size := range []int{1 << 12, 16} {
		board, _ := NewVirtual("esp32", "24:6F:28:00:00:06")
		store := &atImages{MemImageStore: &harden.MemImageStore{Size: 1 << 16}}
		plc := &harden.PLC{
			Golden:         func() harden.Image { return compile(t, golden) },
			GoldenChecksum: compile(t, golden).Checksum(),
			Interval:       time.Millisecond,
			Images:         store,
			ImageBuffer:    size,
			TrialScans:     20,
			Restarts:       -1,
		}
		c := New(board, plc)
		c.HostTimeout = 50 * time.Millisecond
		go func() { c.Stopped(plc.Run(0, c.OnScan)) }()
		until(t, c, "scans", func(s Status) bool { return s.Scans > 2 })
		var a, b message
		call(t, c, whole, &a)
		call(t, c, fmt.Sprintf(`{"op":"update.begin","size":%d}`, len(image)), nil)
		call(t, c, fmt.Sprintf(`{"op":"update.write","data":%q}`, base64.StdEncoding.EncodeToString(image)), nil)
		store.whole = 0
		call(t, c, staged, &b)
		if store.whole != 0 {
			t.Errorf("buffer %d: %d whole slots read", size, store.whole)
		}
		ExpandTrace(a.Trace)
		ExpandTrace(b.Trace)
		if fmt.Sprint(a.Trace) != fmt.Sprint(b.Trace) {
			t.Errorf("buffer %d: %+v whole, %+v staged", size, a.Trace, b.Trace)
		}
		call(t, c, `{"op":"update.abort"}`, nil)
	}
}
