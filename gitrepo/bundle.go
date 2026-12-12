/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package gitrepo

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strings"
)

// packType is an object type's number in a pack.
var packType = map[string]byte{TypeCommit: 1, TypeTree: 2, TypeBlob: 3, TypeTag: 4}

// Bundle writes every reference (refs/heads, refs/tags) and the objects
// they reach as a git bundle, version 2: `git clone FILE` and
// `git fetch FILE` read it. HEAD is listed when its branch exists.
func (r *Repo) Bundle(w io.Writer) error {
	refs, err := r.Refs()
	if err != nil {
		return err
	}
	if len(refs) == 0 {
		return fmt.Errorf("gitrepo: nothing to bundle: no references")
	}
	names := slices.Sorted(func(yield func(string) bool) {
		for k := range refs {
			if !yield(k) {
				return
			}
		}
	})
	var head bytes.Buffer
	head.WriteString("# v2 git bundle\n")
	if b, err := r.st.ReadFile("HEAD"); err == nil {
		if branch, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: "); ok {
			if h, ok := refs[branch]; ok {
				head.WriteString(h.String() + " HEAD\n")
			}
		}
	}
	for _, n := range names {
		head.WriteString(refs[n].String() + " " + n + "\n")
	}
	head.WriteString("\n")

	// Every object the references reach, each once.
	seen := map[Hash]bool{}
	var order []Hash
	var visit func(h Hash) error
	visit = func(h Hash) error {
		if seen[h] {
			return nil
		}
		seen[h] = true
		typ, data, err := r.ReadObject(h)
		if err != nil {
			return err
		}
		order = append(order, h)
		switch typ {
		case TypeCommit:
			c, err := DecodeCommit(data)
			if err != nil {
				return err
			}
			if err := visit(c.Tree); err != nil {
				return err
			}
			for _, p := range c.Parents {
				if err := visit(p); err != nil {
					return err
				}
			}
		case TypeTree:
			entries, err := DecodeTree(data)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if err := visit(e.Hash); err != nil {
					return err
				}
			}
		case TypeTag:
			obj, ok := strings.CutPrefix(string(data), "object ")
			if !ok || len(obj) < 40 {
				return fmt.Errorf("gitrepo: damaged tag %s", h)
			}
			o, err := ParseHash(obj[:40])
			if err != nil {
				return err
			}
			return visit(o)
		}
		return nil
	}
	for _, n := range names {
		if err := visit(refs[n]); err != nil {
			return err
		}
	}

	if _, err := w.Write(head.Bytes()); err != nil {
		return err
	}
	sum := sha1.New()
	pw := io.MultiWriter(w, sum)
	var hdr [12]byte
	copy(hdr[:4], "PACK")
	binary.BigEndian.PutUint32(hdr[4:], 2)
	binary.BigEndian.PutUint32(hdr[8:], uint32(len(order)))
	if _, err := pw.Write(hdr[:]); err != nil {
		return err
	}
	for _, h := range order {
		typ, data, err := r.ReadObject(h)
		if err != nil {
			return err
		}
		// Type and size: 3 bits of type and 4 of size, then 7 bits a byte.
		n := len(data)
		b := []byte{packType[typ]<<4 | byte(n&15)}
		n >>= 4
		for n > 0 {
			b[len(b)-1] |= 0x80
			b = append(b, byte(n&0x7f))
			n >>= 7
		}
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(data)
		if err := zw.Close(); err != nil {
			return err
		}
		if _, err := pw.Write(append(b, z.Bytes()...)); err != nil {
			return err
		}
	}
	_, err = w.Write(sum.Sum(nil))
	return err
}
