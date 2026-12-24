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
	"bytes"
	"regexp"
	"sort"
	"testing"

	"github.com/apiarytech/beedance/compiler"
	"github.com/apiarytech/beedance/lexer"
	"github.com/apiarytech/beedance/object"
	"github.com/apiarytech/beedance/parser"
	"github.com/apiarytech/beedance/sil"
)

// A program that declares a STRUCT, an ENUM and an ARRAY type downloads:
// its image encodes, decodes to the same checksum and encoding, and runs
// as the source says.
func TestImageKeepsTypes(t *testing.T) {
	src := `
TYPE
  Light : (Red, Amber := 5, Green);
  Point : STRUCT x : INT; y : INT := 2; END_STRUCT;
  Row : ARRAY [1..3] OF INT;
END_TYPE
PROGRAM Main
VAR bad : INT; l : Light := Light#Amber; p : Point; r : Row := [1, 2, 3]; n : INT; END_VAR
IF l <> Light#Amber AND l <> Light#Green THEN bad := bad + 1; END_IF;
IF p.y <> 2 OR r[3] <> 3 THEN bad := bad + 2; END_IF;
l := Light#Green;
IF l = Light#Red THEN bad := bad + 4; END_IF;
p.x := p.x + 1;
n := p.x;
END_PROGRAM
`
	im := compile(t, src)
	data, err := EncodeImage(im)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeImage(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Checksum() != im.Checksum() {
		t.Errorf("checksum %08x after the round trip, %08x before", got.Checksum(), im.Checksum())
	}
	again, err := EncodeImage(got)
	if err != nil || !bytes.Equal(again, data) {
		t.Errorf("the decoded image encodes otherwise: %v", err)
	}
	scans, err := Trace(got, TraceOptions{Scans: 3, Slots: []int{globalIn(t, src, "bad"), globalIn(t, src, "n")}})
	if err != nil {
		t.Fatal(err)
	}
	if b, n := scans[2].Values[0].Inspect(), scans[2].Values[1].Inspect(); b != "0" || n != "3" {
		t.Errorf("bad = %s, n = %s after three scans", b, n)
	}
}

// A RETAIN variable of an enumerated type is kept; one of another type's
// does not load.
func TestRetainKeepsEnumeratedValues(t *testing.T) {
	b, ok := appendValue(nil, &object.EnumeratedValue{TypeName: "Light", Value: "Green", Number: 6})
	if !ok {
		t.Fatal("not encoded")
	}
	d := decoder{b: b}
	v, ok := d.value(&object.EnumeratedValue{TypeName: "LIGHT", Value: "Red"})
	if ev, is := v.(*object.EnumeratedValue); !ok || !is || ev.Value != "Green" || ev.Number != 6 {
		t.Errorf("loaded %v %v", v, ok)
	}
	d = decoder{b: b}
	if _, ok := d.value(&object.EnumeratedValue{TypeName: "Mode", Value: "Auto"}); ok {
		t.Error("another type's value loaded")
	}
}

var testProgram = regexp.MustCompile(`(?im)^\s*PROGRAM\s+(TEST_\w+)`)

// Every conformance program downloads and runs from its image as compiled:
// those that declare types among them (the golden suite's finding 5).
func TestConformanceImagesRunAsCompiled(t *testing.T) {
	object.FinalizeBuiltins()
	ids := make([]string, 0, len(sil.Conformance))
	for id := range sil.Conformance {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		src := sil.Conformance[id]
		m := testProgram.FindStringSubmatch(src)
		if m == nil {
			continue
		}
		p := parser.New(lexer.New(src))
		prog := p.ParseProgram()
		if len(p.Errors()) > 0 {
			continue
		}
		cp, err := compiler.NewCompilerWithBuiltins(object.Builtins).CompileProgramUnit(prog, m[1])
		if err != nil {
			continue
		}
		im := ImageOf(cp)
		data, err := EncodeImage(im)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		got, err := DecodeImage(data)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		if got.Checksum() != im.Checksum() {
			t.Errorf("%s: the checksum changed in the round trip", id)
		}
		slots := make([]int, im.Globals)
		for i := range slots {
			slots[i] = i
		}
		want, werr := Trace(im, TraceOptions{Scans: 20, Slots: slots})
		have, herr := Trace(got, TraceOptions{Scans: 20, Slots: slots})
		if (werr == nil) != (herr == nil) || len(want) != len(have) {
			t.Errorf("%s: %d scans (%v) compiled, %d (%v) downloaded", id, len(want), werr, len(have), herr)
			continue
		}
		for s := range want {
			for k := range want[s].Values {
				a, _ := appendValue(nil, want[s].Values[k])
				b, _ := appendValue(nil, have[s].Values[k])
				if !bytes.Equal(a, b) {
					t.Errorf("%s: scan %d, global %d: %s compiled, %s downloaded", id, s, k, want[s].Values[k].Inspect(), have[s].Values[k].Inspect())
					break
				}
			}
		}
	}
}
