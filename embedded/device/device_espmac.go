//go:build tinygo && (esp32c3 || esp32s3 || esp32c6)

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

// readSerial reads the factory MAC from the eFuse words RD_MAC_SPI_SYS_0
// and _1, laid out alike on the ESP32-C3, -S3 and -C6.
func readSerial() []byte {
	return macFromEfuse(esp.EFUSE.RD_MAC_SPI_SYS_0.Get(), esp.EFUSE.RD_MAC_SPI_SYS_1.Get())
}
