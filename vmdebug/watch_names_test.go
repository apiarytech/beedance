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
	"testing"
)

// A variable may have an SFC action qualifier's name (S, R, D, L, ...):
// watching it reads the variable; a statement is still refused.
func TestEvaluateQualifierNames(t *testing.T) {
	s, err := Load(`PROGRAM P
VAR s, r, d, l, n, p : INT; END_VAR
s := 1; r := 2; d := 3; l := 4; n := 5; p := 6;
END_PROGRAM`, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.StepScan(context.Background()); err != nil {
		t.Fatal(err)
	}
	for expr, want := range map[string]string{"s": "1", "r": "2", "d": "3", "l": "4", "n": "5", "p": "6", "s + r": "3", "S": "1", "(d)": "3"} {
		if o, err := s.Evaluate(expr, 0); err != nil {
			t.Errorf("%s: %v", expr, err)
		} else if got := Format(o); got != want {
			t.Errorf("%s = %s, want %s", expr, got, want)
		}
	}
	for _, expr := range []string{"s; r", "IF s = 1 THEN r := 1; END_IF"} {
		if o, err := s.Evaluate(expr, 0); err == nil {
			t.Errorf("%s: a statement was evaluated to %v", expr, o)
		}
	}
}
