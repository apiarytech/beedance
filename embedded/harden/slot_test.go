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
// with an ImageReaderAt no whole slot is copied: a commit, the boot after
// it and the marks read in parts, and the image decoded into imageBuf.
func TestReadSlotAt(t *testing.T) {
	mem := &MemImageStore{Size: 1 << 12}
	at := &atStore{MemImageStore: mem}
	p := newPLC(t, mem)
	p.Images = at
	p.ImageBuffer = 1 << 12
	data := encode(t, counter("100"))
	if len(data) <= readChunk {
		t.Fatalf("image of %d bytes: too short to read in parts", len(data))
	}
	n := 0
	err := p.Run(10, func(*vm.VM) {
		if n++; n == 2 {
			at.whole = 0
			send(t, p, data, 64)
			if at.whole != 0 {
				t.Fatalf("commit read %d whole slots, want none", at.whole)
			}
		}
	})
	if err != nil || p.Active() != 0 || p.OnTrial() {
		t.Fatalf("update: %v, active %d, trial %v", err, p.Active(), p.OnTrial())
	}
	at.whole = 0
	q := newPLC(t, mem)
	q.Images = at
	q.ImageBuffer = 1 << 12
	q.Run(1, nil)
	if q.Active() != 0 || at.whole != 0 {
		t.Fatalf("boot: active %d, %d whole slots read, want slot 0 and none", q.Active(), at.whole)
	}
	at.longest = 0
	if _, ok := q.readSlot(0); !ok || at.longest > readChunk {
		t.Fatalf("readSlot: ok %v, a part of %d bytes, more than %d", ok, at.longest, readChunk)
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

// The buffer made at boot (ImageBuffer) is the one a commit reads into, and
// the boot after; a longer image gets a longer buffer, kept in turn.
func TestImageBufferReused(t *testing.T) {
	mem := &MemImageStore{Size: 1 << 13}
	at := &atStore{MemImageStore: mem}
	p := newPLC(t, mem)
	p.Images = at
	p.ImageBuffer = 1 << 12
	data := encode(t, counter("100"))
	if len(data) > p.ImageBuffer {
		t.Fatalf("image of %d bytes, more than the buffer", len(data))
	}
	var buf *byte
	n := 0
	err := p.Run(10, func(*vm.VM) {
		if n++; n == 1 {
			if cap(p.imageBuf) != p.ImageBuffer {
				t.Fatalf("buffer of %d bytes at boot, want %d", cap(p.imageBuf), p.ImageBuffer)
			}
			buf = &p.imageBuf[:1][0]
		}
		if n == 2 {
			send(t, p, data, 64)
			if &p.imageBuf[:1][0] != buf {
				t.Fatal("the commit made a buffer of its own")
			}
		}
	})
	if err != nil || p.Active() != 0 {
		t.Fatalf("update: %v, active %d", err, p.Active())
	}
	p.ImageBuffer = 16
	p.imageBuf = p.imageBuf[:0:16]
	p.Run(1, nil)
	if p.Active() != 0 || cap(p.imageBuf) < len(data) {
		t.Fatalf("boot with a short buffer: active %d, buffer %d bytes", p.Active(), cap(p.imageBuf))
	}
}
