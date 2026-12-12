/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package object

import (
	"bufio"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

var updatePow = flag.Bool("update-pow", false, "rewrite testdata/pow.txt from math.Pow (GOARCH=386 only)")

// goPowPortable reports whether math.Pow on this GOARCH is Go's portable
// code: no assembly Pow, Exp or Log, and no fused multiply-add.
func goPowPortable() bool {
	switch runtime.GOARCH {
	case "386", "wasm", "arm", "mips", "mipsle":
		return true
	}
	return false
}

// powEdges are the operands where Pow's special cases and rounding turn.
var powEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 2, -2, 0.5, -0.5, 1.5, -1.5, 3, -3, 0.25, 10, -10,
	1e-300, 1e300, -1e300, 4.9e-324, -4.9e-324, 2.2250738585072014e-308,
	math.MaxFloat64, -math.MaxFloat64, 1 << 53, -(1 << 53), 1 << 63, 1 << 64,
	1 + 1.0/(1<<52), 1 - 1.0/(1<<53), math.Pi, math.E, 0.1, 1.0 / 3,
	math.Inf(1), math.Inf(-1), math.NaN(),
}

// powPairs are the pairs the tests hold: every pair of powEdges, then
// random ones of three kinds (any bits, moderate reals, a positive base
// with a fractional exponent), from a fixed seed.
func powPairs(random int) [][2]float64 {
	var pairs [][2]float64
	for _, x := range powEdges {
		for _, y := range powEdges {
			pairs = append(pairs, [2]float64{x, y})
		}
	}
	rng := rand.New(rand.NewSource(61131))
	for i := 0; i < random; i++ {
		var x, y float64
		switch i % 3 {
		case 0:
			x, y = math.Float64frombits(rng.Uint64()), math.Float64frombits(rng.Uint64())
		case 1:
			x, y = (rng.Float64()-0.5)*200, (rng.Float64()-0.5)*40
		default:
			x, y = rng.ExpFloat64()*10, rng.NormFloat64()*8
		}
		pairs = append(pairs, [2]float64{x, y})
	}
	return pairs
}

// samePow reports whether two results are the same bits, any two NaNs
// counting as the same.
func samePow(a, b float64) bool {
	if math.IsNaN(a) && math.IsNaN(b) {
		return true
	}
	return math.Float64bits(a) == math.Float64bits(b)
}

// TestPowMatchesPortableGo holds Pow to math.Pow where math.Pow is Go's
// portable code (GOARCH=386 shows it on an amd64 machine).
func TestPowMatchesPortableGo(t *testing.T) {
	if !goPowPortable() {
		t.Skipf("math.Pow on %s is not Go's portable code; TestPowVectors holds Pow here", runtime.GOARCH)
	}
	bad := 0
	for _, p := range powPairs(300000) {
		got, want := Pow(p[0], p[1]), math.Pow(p[0], p[1])
		if !samePow(got, want) {
			if bad++; bad <= 10 {
				t.Errorf("Pow(%v, %v) = %v (%#x), math.Pow %v (%#x)", p[0], p[1], got, math.Float64bits(got), want, math.Float64bits(want))
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d pairs differ", bad)
	}
}

// TestPowVectors holds Pow, on every processor, to the bits Go's portable
// math.Pow gave in testdata/pow.txt (written with GOARCH=386 and
// -update-pow).
func TestPowVectors(t *testing.T) {
	const file = "testdata/pow.txt"
	if *updatePow {
		if !goPowPortable() {
			t.Fatalf("-update-pow needs a GOARCH where math.Pow is portable, as 386")
		}
		var b strings.Builder
		b.WriteString("# x y math.Pow(x, y), float64 bits in hex, from Go's portable math.Pow (GOARCH=386)\n")
		for _, p := range powPairs(6000) {
			fmt.Fprintf(&b, "%016x %016x %016x\n", math.Float64bits(p[0]), math.Float64bits(p[1]), math.Float64bits(math.Pow(p[0], p[1])))
		}
		if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n, bad, fractional := 0, 0, 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		var w [3]float64
		for i, field := range strings.Fields(line) {
			u, err := strconv.ParseUint(field, 16, 64)
			if err != nil {
				t.Fatalf("%s: %q: %v", file, line, err)
			}
			w[i] = math.Float64frombits(u)
		}
		n++
		if _, yf := math.Modf(w[1]); yf != 0 && w[0] > 0 && !math.IsInf(w[0], 0) {
			fractional++
		}
		if got := Pow(w[0], w[1]); !samePow(got, w[2]) {
			if bad++; bad <= 10 {
				t.Errorf("Pow(%v, %v) = %#x, want %#x", w[0], w[1], math.Float64bits(got), math.Float64bits(w[2]))
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n < 6000 || fractional < 2000 {
		t.Fatalf("%s holds %d vectors, %d with a fractional exponent; regenerate it", file, n, fractional)
	}
	if bad > 0 {
		t.Errorf("%d of %d vectors differ", bad, n)
	}
}

// TestPowDiffersFromNative counts how often math.Pow on this processor
// differs from Pow, so a log shows what the portable code changes here.
func TestPowDiffersFromNative(t *testing.T) {
	diff := 0
	pairs := powPairs(30000)
	for _, p := range pairs {
		if !samePow(Pow(p[0], p[1]), math.Pow(p[0], p[1])) {
			diff++
		}
	}
	t.Logf("%s: math.Pow differs from Pow on %d of %d pairs", runtime.GOARCH, diff, len(pairs))
}
