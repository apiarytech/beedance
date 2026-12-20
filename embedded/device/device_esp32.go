//go:build tinygo && esp32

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

import "device/esp"

const model = "ESP32"

// readSerial reads the factory MAC from eFuse block 0, words 1 and 2.
func readSerial() []byte {
	return macFromEfuse(esp.EFUSE.BLK0_RDATA1.Get(), esp.EFUSE.BLK0_RDATA2.Get())
}
