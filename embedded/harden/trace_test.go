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
	"strings"
	"testing"
	"time"

	"github.com/apiarytech/beedance/compiler"
	"github.com/apiarytech/beedance/lexer"
	"github.com/apiarytech/beedance/object"
	"github.com/apiarytech/beedance/parser"
)

const traced = `
PROGRAM Main
VAR
	start AT %IX0.0 : BOOL;
	level AT %IW0 : INT;
	lamp AT %QX0.0 : BOOL;
	t : TON;
	n : DINT;
	twice : INT;
END_VAR
t(IN := start, PT := T#50ms);
lamp := t.Q;
twice := level * 2;
n := n + 1;
END_PROGRAM
`

func compiled(t *testing.T, src string) *compiler.CompiledProgram {
	t.Helper()
	object.FinalizeBuiltins()
	p := parser.New(lexer.New(src))
	prog := p.ParseProgram()
	cp, err := compiler.NewCompilerWithBuiltins(object.Builtins).CompileProgramUnit(prog, "Main")
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

// globalOf is the global a variable of traced is in.
func globalOf(t *testing.T, name string) int {
	t.Helper()
	cp := compiled(t, traced)
	for _, v := range cp.Variables {
		if strings.EqualFold(v.Name, name) {
			return v.Global
		}
	}
	t.Fatalf("no %s", name)
	return -1
}

func TestTraceCountsScansNotTime(t *testing.T) {
	im := compile(t, traced)
	o := TraceOptions{
		Scans:     10,
		Interval:  10 * time.Millisecond,
		Inputs:    map[int]map[string]any{2: {"%IX0.0": true, "%IW0": 21.0}},
		Slots:     []int{globalOf(t, "n"), globalOf(t, "twice")},
		Addresses: []string{"%QX0.0"},
	}
	got, err := Trace(im, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 {
		t.Fatalf("%d scans", len(got))
	}
	// The timer starts at scan 2 (20 ms) and is done 50 ms later: scan 7.
	for i, s := range got {
		scan := i + 1
		want := "false"
		if scan >= 7 {
			want = "true"
		}
		if lamp := s.Values[2].Inspect(); lamp != want {
			t.Errorf("scan %d: lamp %s", scan, lamp)
		}
		if n := s.Values[0].Inspect(); n != fmt.Sprint(scan) {
			t.Errorf("scan %d: n %s", scan, n)
		}
		if scan >= 2 && s.Values[1].Inspect() != "42" {
			t.Errorf("scan %d: twice %s", scan, s.Values[1].Inspect())
		}
		if i > 0 && s.Sum == got[i-1].Sum {
			t.Errorf("scan %d: the sum did not change", scan)
		}
	}
	// Again, slower: the same scans, the same sums.
	again, err := Trace(compile(t, traced), o)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if again[i].Sum != got[i].Sum {
			t.Errorf("scan %d: sum %08x, then %08x", i+1, got[i].Sum, again[i].Sum)
		}
	}
}

func TestTraceFails(t *testing.T) {
	if _, err := Trace(compile(t, traced), TraceOptions{Scans: 0}); !errors.Is(err, ErrTraceScans) {
		t.Errorf("0 scans: %v", err)
	}
	if _, err := Trace(compile(t, traced), TraceOptions{Scans: MaxTraceScans + 1}); !errors.Is(err, ErrTraceScans) {
		t.Errorf("too many scans: %v", err)
	}
	_, err := Trace(compile(t, traced), TraceOptions{Scans: 3, Inputs: map[int]map[string]any{1: {"%IX0.0": 1.0}}})
	if err == nil || !strings.Contains(err.Error(), "scan 1: %IX0.0") {
		t.Errorf("a number for a BOOL: %v", err)
	}
	// A fault: the scans before it are kept.
	got, err := Trace(compile(t, counter("1")), TraceOptions{Scans: 5, Inputs: map[int]map[string]any{3: {"%IX0.0": true}}})
	if err == nil || !strings.HasPrefix(err.Error(), "scan 3:") || len(got) != 2 {
		t.Errorf("a fault at scan 3: %d scans, %v", len(got), err)
	}
}

// A TOD's year is 0 and a DT's may be far from 1970: an image keeps them,
// and a downloaded program computes what the source says.
func TestImageKeepsTimesOfDay(t *testing.T) {
	src := `
PROGRAM Main
VAR bad : INT; tod1 : TOD; dt0 : DT := DT#2024-03-01-10:00:00; END_VAR
tod1 := ADD_TOD_TIME(TOD#10:00:00, T#90m);
IF tod1 <> TOD#11:30:00 THEN bad := bad + 1; END_IF;
IF CONCAT_TOD(11, 30, 0, 0) <> tod1 OR CONCAT_DT(2024, 3, 1, 10, 0, 0, 0) <> dt0 THEN bad := bad + 2; END_IF;
IF DT#0001-01-01-00:00:00 = dt0 THEN bad := bad + 4; END_IF;
END_PROGRAM
`
	b, err := EncodeImage(compile(t, src))
	if err != nil {
		t.Fatal(err)
	}
	im, err := DecodeImage(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Trace(im, TraceOptions{Scans: 1, Slots: []int{globalIn(t, src, "bad")}})
	if err != nil {
		t.Fatal(err)
	}
	if v := got[0].Values[0].Inspect(); v != "0" {
		t.Errorf("bad = %s after the image's round trip", v)
	}
}

// A RETAIN DT saved by a firmware before the seconds' tag still loads.
func TestRetainReadsTheOldTimeTag(t *testing.T) {
	dt := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	old := appendU64([]byte{tagDateAndTime}, uint64(dt.UnixNano()))
	d := decoder{b: old}
	v, ok := d.value(&object.DateAndTime{Value: time.Unix(0, 0).UTC()})
	if !ok || !v.(*object.DateAndTime).Value.Equal(dt) {
		t.Errorf("the old tag: %v %v", v, ok)
	}
	newer, _ := appendValue(nil, &object.TimeOfDay{Value: time.Date(0, 1, 1, 10, 0, 0, 0, time.UTC)})
	d = decoder{b: newer}
	v, ok = d.value(&object.TimeOfDay{Value: time.Unix(0, 0).UTC()})
	if !ok || v.(*object.TimeOfDay).Value.Hour() != 10 || v.(*object.TimeOfDay).Value.Year() != 0 {
		t.Errorf("the new tag: %v %v", v, ok)
	}
}

func globalIn(t *testing.T, src, name string) int {
	t.Helper()
	object.FinalizeBuiltins()
	p := parser.New(lexer.New(src))
	cp, err := compiler.NewCompilerWithBuiltins(object.Builtins).CompileProgramUnit(p.ParseProgram(), "Main")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range cp.Variables {
		if strings.EqualFold(v.Name, name) {
			return v.Global
		}
	}
	t.Fatalf("no %s", name)
	return -1
}

// A program of located variables alone is an image too: the first lesson,
// a lamp wired to a button, downloads.
func TestImageOfLocatedAlone(t *testing.T) {
	src := `PROGRAM Main
VAR b AT %IX0.0 : BOOL; q AT %QX0.0 : BOOL; END_VAR
q := b;
END_PROGRAM`
	data, err := EncodeImage(compile(t, src))
	if err != nil {
		t.Fatal(err)
	}
	im, err := DecodeImage(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Trace(im, TraceOptions{Scans: 2, Inputs: map[int]map[string]any{2: {"%IX0.0": true}}, Addresses: []string{"%QX0.0"}})
	if err != nil || got[0].Values[0].Inspect() != "false" || got[1].Values[0].Inspect() != "true" {
		t.Fatalf("%v %v", got, err)
	}
}
