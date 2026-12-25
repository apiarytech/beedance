/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package sfc_test

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/apiarytech/beedance/sil"
)

// mixedCharts returns n charts whose actions mix qualifiers across steps,
// chosen at random from seed: each of four steps, in a ring, names Tick
// and up to three of the actions A0..A2, each with any qualifier.
func mixedCharts(seed int64, n int) string {
	r := rand.New(rand.NewSource(seed))
	quals := []string{"N", "P", "P1", "P0", "S", "R", "D", "L", "SD", "DS", "SL"}
	var b strings.Builder
	for k := range n {
		fmt.Fprintf(&b, "PROGRAM TEST_Mixed%d\nVAR_OUTPUT failures : INT; done : BOOL; scans, c0, c1, c2 : INT; END_VAR\n", k)
		b.WriteString("ACTION Tick: scans := scans + 1; END_ACTION\n")
		for a := range 3 {
			fmt.Fprintf(&b, "ACTION A%d: c%d := c%d + 1; END_ACTION\n", a, a, a)
		}
		for s := range 4 {
			kw := "STEP"
			if s == 0 {
				kw = "INITIAL_STEP"
			}
			fmt.Fprintf(&b, "%s S%d: Tick(N);", kw, s)
			for a := range 3 {
				if r.Intn(3) == 0 {
					continue
				}
				q := quals[r.Intn(len(quals))]
				switch q {
				case "D", "L", "SD", "DS", "SL":
					fmt.Fprintf(&b, " A%d(%s, T#%dMS);", a, q, 10*(1+r.Intn(8)))
				default:
					fmt.Fprintf(&b, " A%d(%s);", a, q)
				}
			}
			b.WriteString(" END_STEP\n")
		}
		for s := range 4 {
			fmt.Fprintf(&b, "TRANSITION FROM S%d TO S%d := scans MOD %d = %d; END_TRANSITION\n", s, (s+1)%4, 3+r.Intn(5), r.Intn(3))
		}
		b.WriteString("END_PROGRAM\n")
	}
	return b.String()
}

// The lowering writes only the qualifiers an action uses; charts that mix
// them on one action run on the VM as on the evaluator, scan by scan.
func TestMixedQualifiersAgree(t *testing.T) {
	src := mixedCharts(61131, 60)
	results, err := sil.Run(context.Background(), src, sil.Options{Engines: []sil.Engine{sil.Evaluator, sil.VM}, MaxScans: 150})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 60 {
		t.Fatalf("%d results, want 60", len(results))
	}
	for _, r := range results {
		for _, e := range r.Engines {
			if e.Err != "" {
				t.Errorf("%s on %s: %s", r.Name, e.Engine, e.Err)
			}
		}
		if r.Mismatch != "" {
			t.Errorf("%s: engines differ: %s", r.Name, r.Mismatch)
		}
	}
}
