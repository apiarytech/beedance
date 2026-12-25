//go:build tinygo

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

import "runtime/volatile"

// ClearStack writes zeros over at least n bytes of the calling
// goroutine's stack below the caller's frame. TinyGo's collector takes
// any word on a stack for a pointer, and a frame does not write every
// slot it has: words left by calls that have returned, under the stack
// pointer, are read again as live once a later call's frame covers them.
// On a board they kept the state of a trace that had returned (its image,
// VMs and values, 11 KB on the classic ESP32) until the next trace.
// Clearing the stack after a deep call lets the collector free what it
// referred to. n must leave room on the goroutine's stack: each 256 bytes
// cleared is a frame of a little more.
func ClearStack(n int) {
	if n > 0 {
		clearStack(n)
	}
}

//go:noinline
func clearStack(n int) {
	var b [64]uint32
	for i := range b {
		volatile.StoreUint32(&b[i], 0)
	}
	if n > len(b)*4 {
		clearStack(n - len(b)*4)
	}
	volatile.StoreUint32(&b[0], 0)
}
