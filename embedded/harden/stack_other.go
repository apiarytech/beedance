//go:build !tinygo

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

// ClearStack does nothing where Go's collector is precise: TinyGo's reads
// the words a returned call left on a stack (stack_tinygo.go).
func ClearStack(n int) {}
