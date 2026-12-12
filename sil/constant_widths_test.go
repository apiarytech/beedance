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

import "testing"

// Bit-string constants of one value and different widths are different
// constants: the compiler's pool once shared WORD#0 with BYTE#0, so the
// VM started b as a WORD and its arithmetic wrapped at 16 bits.
const constantWidths = `
PROGRAM TEST_ConstantWidths
VAR_OUTPUT failures : INT; message : STRING; END_VAR
VAR
  w : WORD := WORD#0;
  b : BYTE := BYTE#0;
  l : LWORD := LWORD#1;
  d : DWORD := DWORD#1;
END_VAR
b := b - BYTE#1;
IF b <> BYTE#16#FF THEN failures := failures + 1; message := 'byte'; END_IF;
w := NOT w;
IF w <> WORD#16#FFFF THEN failures := failures + 1; message := 'word'; END_IF;
d := ROL(d, 32);
IF d <> DWORD#1 THEN failures := failures + 1; message := 'dword'; END_IF;
l := SHL(l, 40);
IF l <> LWORD#16#10000000000 THEN failures := failures + 1; message := 'lword'; END_IF;
END_PROGRAM
`

func TestConstantWidths(t *testing.T) { runOnEveryEngine(t, constantWidths) }
