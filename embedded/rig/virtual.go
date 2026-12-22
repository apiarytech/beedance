/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package rig

import (
	"fmt"
	"strings"
	"sync"
)

// Virtual is a board in software, wired as the Pico rig's bench
// (embedded/rig/pico, bench.st): each output %QX0.n drives the input
// %IX0.n, and the three analog inputs %IW0 .. %IW2 read what Set gave
// them (2048 to start). The host sets an input with the set op; an
// output written later drives it again.
type Virtual struct {
	mu     sync.Mutex
	in     [8]bool
	out    [8]bool
	analog [3]int
}

// NewVirtual returns a Board over a new Virtual, with model and serial as
// its identity.
func NewVirtual(model, serial string) (*Board, *Virtual) {
	v := &Virtual{analog: [3]int{2048, 2048, 2048}}
	b := &Board{Model: model, Serial: func() string { return serial },
		DigitalIn: map[string]func() bool{}, DigitalOut: map[string]func(bool){}, AnalogIn: map[string]func() int{},
		SetInput: v.Set}
	for i := range 8 {
		b.DigitalIn[fmt.Sprintf("%%IX0.%d", i)] = func() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.in[i] }
		b.DigitalOut[fmt.Sprintf("%%QX0.%d", i)] = func(on bool) { v.mu.Lock(); defer v.mu.Unlock(); v.out[i], v.in[i] = on, on }
	}
	for i := range 3 {
		b.AnalogIn[fmt.Sprintf("%%IW%d", i)] = func() int { v.mu.Lock(); defer v.mu.Unlock(); return v.analog[i] }
	}
	return b, v
}

// Set sets an input: %IX0.n to a bool, %IWn to a number.
func (v *Virtual) Set(addr string, value any) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	addr = strings.ToUpper(addr)
	var i int
	if _, err := fmt.Sscanf(addr, "%%IX0.%d", &i); err == nil && i >= 0 && i < 8 {
		on, ok := value.(bool)
		if !ok {
			return fmt.Errorf("%s: %v is not a BOOL", addr, value)
		}
		v.in[i] = on
		return nil
	}
	if _, err := fmt.Sscanf(addr, "%%IW%d", &i); err == nil && i >= 0 && i < 3 {
		n, ok := value.(float64)
		if !ok {
			return fmt.Errorf("%s: %v is not a number", addr, value)
		}
		v.analog[i] = int(n)
		return nil
	}
	return fmt.Errorf("%s: not an input of this board", addr)
}

// Output returns output n's state.
func (v *Virtual) Output(n int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.out[n]
}
