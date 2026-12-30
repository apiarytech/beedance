/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package compiler

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/apiarytech/beedance/ast"
	"github.com/apiarytech/beedance/object"
)

// A program compiles only the library POUs it reaches, and each OSCAT block
// and function compiles with what it reaches: nothing it needs is left out.
func TestReachableOSCAT(t *testing.T) {
	object.FinalizeBuiltins()
	var lib string
	for _, f := range []string{oscatPath, "../reference/beedance_building_100.st"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Skip(err)
		}
		lib += string(b) + "\n"
	}
	var blocks, funcs []string
	for _, s := range parse(t, lib).Statements {
		switch n := s.(type) {
		case *ast.FunctionBlockDeclaration:
			blocks = append(blocks, n.Name.Value)
		case *ast.FunctionDeclaration:
			funcs = append(funcs, n.Name.Value)
		}
	}
	// These bound an array by a constant declared after it, which beedance does
	// not resolve yet, pruned or not.
	known := map[string]bool{"FIFO_16": true, "FIFO_32": true, "STACK_16": true, "STACK_32": true, "TIMER_P4": true}
	type unit struct {
		what, prog string
		function   bool
	}
	var units []unit
	for _, b := range blocks {
		if !known[b] {
			units = append(units, unit{what: "block " + b, prog: "PROGRAM P\nVAR x : " + b + "; END_VAR\nx();\nEND_PROGRAM"})
		}
	}
	// A function is reached through a block whose body names it.
	for _, f := range funcs {
		units = append(units, unit{what: "function " + f, function: true,
			prog: "FUNCTION_BLOCK W\nVAR r : BOOL; END_VAR\nIF r THEN r := " + f + " = " + f + "; END_IF;\nEND_FUNCTION_BLOCK\nPROGRAM P\nVAR w : W; END_VAR\nw();\nEND_PROGRAM"})
	}
	// The library is parsed once a shard, not once a unit: parsing its 400 KB
	// for each of them took most of go test's ten minutes on an emulated
	// ARMv6. Lowering a tree already lowered leaves it as it is, so the units
	// of a shard share one; shards do not, since lowering writes to the tree.
	const shards = 4
	t.Run("units", func(t *testing.T) {
		for shard := range shards {
			t.Run(strconv.Itoa(shard), func(t *testing.T) {
				t.Parallel()
				library := parse(t, lib).Statements
				for i := shard; i < len(units); i += shards {
					u := units[i]
					program := parse(t, u.prog)
					program.Statements = append(program.Statements, library...)
					c := NewCompilerWithBuiltins(object.Builtins)
					c.AllowInputWrites = true // OSCAT is CODESYS's dialect
					_, err := c.CompileProgramUnit(program, "P")
					if err != nil && (!u.function || strings.Contains(err.Error(), "undefined")) {
						t.Errorf("%s: %v", u.what, err)
					}
				}
			})
		}
	})
	// C_TO_F alone leaves the rest of OSCAT out.
	pous := parse(t, "PROGRAM P\nVAR r : REAL; END_VAR\nr := C_TO_F(1.0);\nEND_PROGRAM\n"+lib).Statements
	kept := reachable(pous[0], pous[1:])
	if len(kept) > 30 {
		t.Errorf("C_TO_F kept %d statements of %d", len(kept), len(pous)-1)
	}
}
