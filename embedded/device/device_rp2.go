//go:build tinygo && (rp2040 || rp2350)

/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package device

import "machine"

// readSerial asks the flash chip for its unique ID (command 0x4B), which
// TinyGo's machine.DeviceID does with execute-in-place paused.
func readSerial() []byte {
	return append([]byte(nil), machine.DeviceID()...)
}
