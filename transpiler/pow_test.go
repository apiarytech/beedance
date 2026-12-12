/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package transpiler

import (
	"os"
	"strings"
	"testing"
)

// TestPowHelper holds powHelper to object/pow.go, so the transpiled power
// is the code every other engine runs.
func TestPowHelper(t *testing.T) {
	src, err := os.ReadFile("../object/pow.go")
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may have CRLF line ends.
	body := strings.ReplaceAll(string(src), "\r\n", "\n")
	start := strings.Index(body, "func Pow(")
	if start < 0 {
		t.Fatal("object/pow.go has no func Pow")
	}
	body = body[start:]
	for _, r := range [][2]string{
		{"math.", "gomath."}, {"powOddInt", "iecPowOddInt"}, {"powExp", "iecPowExp"},
		{"powLog", "iecPowLog"}, {"Pow(", "iecPow("},
	} {
		body = strings.ReplaceAll(body, r[0], r[1])
	}
	if !strings.Contains(powHelper, "\n"+body+"\n") {
		t.Errorf("powHelper is not object/pow.go's Pow, Exp and Log; regenerate it from there")
	}
}
