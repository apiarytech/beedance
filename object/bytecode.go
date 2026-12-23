/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under:
 * - GPL v2.0
 * - Commercial
 *
 * You may choose to use this software under the terms of either license.
 * See the LICENSE files in the project root for full license text.
 */

package object

import "github.com/apiarytech/beedance/code"

// Bytecode holds the compiled instructions and the constant pool for a
// program or function. It lives here, and not in the compiler, so that a
// firmware that only runs programs (vm, embedded/harden) links no
// compiler, parser or their tables; the compiler names it
// compiler.Bytecode.
type Bytecode struct {
	Instructions code.Instructions
	Constants    []Object
	// Lines maps the instructions to the statements of the source, for a
	// debugger.
	Lines []SourceLine
}
