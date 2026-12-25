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

import (
	"errors"
	"testing"

	"github.com/apiarytech/beedance/vm"
)

// atStore is a MemImageStore that is also an ImageReaderAt. It counts
// the whole slots read, and the longest part.
type atStore struct {
	*MemImageStore
	whole   int
	longest int
}

func (a *atStore) ReadImage(i int) ([]byte, error) {
	a.whole++
	return a.MemImageStore.ReadImage(i)
}

func (a *atStore) ReadImageAt(i int, p []byte, off int) error {
	if off < 0 || off+len(p) > a.Size {
		return errors.New("read past the slot")
	}
	a.longest = max(a.longest, len(p))
	for k := range p {
		p[k] = 0xFF
		if off+k < len(a.Slots[i]) {
			p[k] = a.Slots[i][off+k]
		}
	}
	return nil
}

// readAt makes newPLC's store an atStore.
var readAt bool

func testStore(m *MemImageStore) ImageStore {
	if readAt {
		return &atStore{MemImageStore: m}
	}
	return m
}

// The update tests again, the slots read in parts.
func TestUpdatesReadAt(t *testing.T) {
	readAt = true
	defer func() { readAt = false }()
	for name, f := range map[string]func(*testing.T){
		"RunsAndIsKept":   TestUpdateRunsAndIsKept,
		"RollsBack":       TestUpdateRollsBack,
		"ResetOnTrial":    TestUpdateResetOnTrial,
		"Holds":           TestUpdateHolds,
		"Refused":         TestUpdateRefused,
		"NewFirmware":     TestUpdateNewFirmware,
		"ReloadsFromSlot": TestUpdateReloadsFromSlot,
		"Admit":           TestUpdateAdmit,
		"HaltOnTrial":     TestHaltOnTrial,
	} {
		t.Run(name, f)
	}
}

// Both ways of reading a slot agree on every slot, sound or spoiled, and
// the parts read never copy the image: a commit, the boot after it, and
// the marks read no whole slot but the image that runs.
func TestReadSlotAt(t *testing.T) {
	mem := &MemImageStore{Size: 1 << 12}
	at := &atStore{MemImageStore: mem}
	p := newPLC(t, mem)
	p.Images = at
	data := encode(t, counter("100"))
	if len(data) <= readChunk {
		t.Fatalf("image of %d bytes: too short to read in parts", len(data))
	}
	n := 0
	err := p.Run(10, func(*vm.VM) {
		if n++; n == 2 {
			at.whole = 0
			send(t, p, data, 64)
			if at.whole != 1 {
				t.Fatalf("commit read %d whole slots, want 1 (to decode it)", at.whole)
			}
		}
	})
	if err != nil || p.Active() != 0 || p.OnTrial() {
		t.Fatalf("update: %v, active %d, trial %v", err, p.Active(), p.OnTrial())
	}
	at.whole = 0
	q := newPLC(t, mem)
	q.Images = at
	q.Run(1, nil)
	if q.Active() != 0 || at.whole != 1 {
		t.Fatalf("boot: active %d, %d whole slots read, want slot 0 and 1", q.Active(), at.whole)
	}
	if at.longest > readChunk {
		t.Fatalf("a part of %d bytes, more than %d", at.longest, readChunk)
	}

	sound := append([]byte(nil), mem.Slots[0]...)
	plain := newPLC(t, mem)
	check := func(what string) {
		t.Helper()
		s1, ok1 := plain.readSlot(0)
		s2, ok2 := p.readSlot(0)
		if s1 != s2 || ok1 != ok2 {
			t.Fatalf("%s: whole %+v %v, in parts %+v %v", what, s1, ok1, s2, ok2)
		}
	}
	check("sound")
	for k := range sound {
		mem.Slots[0] = append([]byte(nil), sound...)
		mem.Slots[0][k] ^= 0x10
		check("byte flipped")
	}
	for n := range len(sound) {
		mem.Slots[0] = sound[:n]
		check("cut short")
	}
	mem.Slots[0] = append(append([]byte(nil), sound...), make([]byte, 64)...)
	check("zeros after")
	mem.Slots[0] = nil
	check("empty")
}
