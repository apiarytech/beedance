/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package vmdebug

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/apiarytech/beedance/sil"
)

// TestEnginesShowTheSame checks that every engine shows the program's
// variables with the same text after a scan, and after a write and a scan:
// a STRING with a # in it (#66), names Go cannot use (#67), a function a
// debug build once could not compile (#68), and a program's VAR_EXTERNAL
// of a configuration's resource and of a VAR_GLOBAL (#69).
func TestEnginesShowTheSame(t *testing.T) {
	engines := []Engine{EngineVM, EngineEvaluator}
	if sil.GoEngineAvailable() == nil && !testing.Short() {
		engines = append(engines, EngineGo)
	}
	for _, tc := range []struct {
		name, program, src string
		set                [][2]string
		want, afterSet     string
	}{
		{name: "string with #", src: `
PROGRAM Main
VAR s : STRING; h : STRING := 'a#b'; w : WSTRING := "T#2s"; END_VAR
s := TIME_TO_STRING(T#1s);
END_PROGRAM`,
			set:  [][2]string{{"h", "'x#y'"}},
			want: `s='T#1s' h='a#b' w="T#2s"`, afterSet: `s='T#1s' h='x#y' w="T#2s"`},
		{name: "Go's words", src: `
PROGRAM Main
VAR init : INT; continue : INT; switch : INT; len : STRING(4) := 'abcd'; END_VAR
init := init + 1; continue := continue + 2; switch := 3;
END_PROGRAM`,
			set:  [][2]string{{"init", "10"}, {"continue", "20"}},
			want: `init=1 continue=2 switch=3 len='abcd'`, afterSet: `init=11 continue=22 switch=3 len='abcd'`},
		{name: "in-out and a defaulted input", src: `
FUNCTION BUMP
VAR_IN_OUT v : INT; END_VAR
VAR_INPUT step : INT := 1; s : INT; err : INT; END_VAR
v := v + step + s + err;
END_FUNCTION
FUNCTION SUMA : INT
VAR_IN_OUT out : ARRAY[0..1] OF INT; END_VAR
VAR_INPUT i : ARRAY[0..1] OF INT; END_VAR
SUMA := out[0] + i[1];
END_FUNCTION
PROGRAM Main
VAR x : INT; r : INT; a : ARRAY[0..1] OF INT := [1, 2]; END_VAR
BUMP(v := x);
r := SUMA(out := a, i := a);
END_PROGRAM`,
			want: `x=1 r=3`, set: [][2]string{{"x", "10"}}, afterSet: `x=11 r=3`},
		{name: "external of a resource", program: "Main", src: `
PROGRAM Main
VAR k : INT; END_VAR
VAR_EXTERNAL rg : INT; g : INT; END_VAR
k := rg + g;
END_PROGRAM
CONFIGURATION CF
VAR_GLOBAL g : INT := 5; END_VAR
RESOURCE R1 ON PLC
VAR_GLOBAL rg : INT := 7; END_VAR
TASK T1(INTERVAL := T#10ms, PRIORITY := 1);
PROGRAM P1 WITH T1 : Main;
END_RESOURCE
END_CONFIGURATION`,
			set:  [][2]string{{"rg", "40"}},
			want: `k=12 rg=7 g=5`, afterSet: `k=45 rg=40 g=5`},
		{name: "external of a VAR_GLOBAL", src: `
VAR_GLOBAL top : INT := 3; END_VAR
PROGRAM Main
VAR_EXTERNAL top : INT; END_VAR
top := top + 1;
END_PROGRAM`,
			set:  [][2]string{{"top", "100"}},
			want: `top=4`, afterSet: `top=101`},
	} {
		for _, e := range engines {
			t.Run(tc.name+"/"+string(e), func(t *testing.T) {
				s, err := Load(strings.TrimSpace(tc.src)+"\n", Options{Engine: e, Program: tc.program})
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				shown := func() string {
					var out []string
					for _, v := range s.Globals() {
						if v.Name == "a" {
							continue // an array: engines show its members, not a text
						}
						out = append(out, v.Name+"="+v.Text())
					}
					return strings.Join(out, " ")
				}
				scan := func() {
					t.Helper()
					st, err := s.StepScan(context.Background())
					if err != nil || st.Reason != OnScanEnd {
						t.Fatalf("scan: %v %s %s", err, st.Reason, st.Message)
					}
				}
				scan()
				if got := shown(); got != tc.want {
					t.Errorf("after a scan:\n got %s\nwant %s", got, tc.want)
				}
				for _, kv := range tc.set {
					if err := s.Set(kv[0], kv[1]); err != nil {
						t.Fatalf("set %s: %v", kv[0], err)
					}
				}
				scan()
				if got := shown(); got != tc.afterSet {
					t.Errorf("after a write and a scan:\n got %s\nwant %s", got, tc.afterSet)
				}
			})
		}
	}
}

// TestEnginesStepTheSame checks that a chart's timed steps move at the
// same scan on every engine: the evaluator once started the initial step's
// time when the program was built, a scan before the VM, and left S0 a
// scan early (IEC-12 in beespace's golden suite).
func TestEnginesStepTheSame(t *testing.T) {
	engines := []Engine{EngineVM, EngineEvaluator}
	if sil.GoEngineAvailable() == nil && !testing.Short() {
		engines = append(engines, EngineGo)
	}
	trace := map[Engine][]string{}
	for _, e := range engines {
		s, err := Load(sil.Conformance["IEC-12"], Options{Engine: e, Interval: 10 * time.Millisecond})
		if err != nil {
			t.Fatal(e, err)
		}
		for range 8 {
			if _, err := s.StepScan(context.Background()); err != nil {
				t.Fatal(e, err)
			}
			var out []string
			for _, v := range s.Globals() {
				switch v.Name {
				case "failures", "done", "n", "wasX", "tAt":
					out = append(out, v.Name+"="+v.Text())
				}
			}
			trace[e] = append(trace[e], strings.Join(out, " "))
		}
		s.Close()
	}
	want := trace[EngineVM]
	if want[3] != "failures=0 done=FALSE n=4 wasX=TRUE tAt=T#0s" {
		t.Errorf("vm, scan 4: %s", want[3])
	}
	for _, e := range engines[1:] {
		for i := range want {
			if trace[e][i] != want[i] {
				t.Errorf("%s, scan %d: %s\n vm: %s", e, i+1, trace[e][i], want[i])
			}
		}
	}
}
