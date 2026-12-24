/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package sil_test

import (
	"context"
	"testing"
	"time"

	"github.com/apiarytech/beedance/sil"
)

// TestConformanceOnEveryEngine runs each item's program on the evaluator,
// the VM and the transpiled Go (where the Go toolchain is), which must pass
// and agree scan by scan.
func TestConformanceOnEveryEngine(t *testing.T) {
	engines := []sil.Engine{sil.Evaluator, sil.VM}
	if sil.GoEngineAvailable() == nil && !testing.Short() {
		engines = append(engines, sil.Go)
	}
	for id, src := range sil.Conformance {
		t.Run(id, func(t *testing.T) {
			results, err := sil.Run(context.Background(), src, sil.Options{Engines: engines, MaxScans: 100, GoTimeout: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			if len(results) == 0 {
				t.Fatal("no test program")
			}
			for _, r := range results {
				if !r.Passed {
					t.Errorf("%s failed: mismatch %q", r.Name, r.Mismatch)
					for _, e := range r.Engines {
						t.Logf("    %s: %v", e.Engine, e.Problems())
					}
				}
			}
		})
	}
}
