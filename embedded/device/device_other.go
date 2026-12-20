//go:build tinygo && !rp2040 && !rp2350 && !esp32 && !esp32c3 && !esp32s3 && !esp32c6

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

const model = "unknown"

func readSerial() []byte { return nil }
