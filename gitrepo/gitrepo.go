/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

// Package gitrepo keeps revisions of a program or project in a git
// repository, written in Go's standard library alone: no git program, no
// cgo, nothing beyond it to vet, so it builds for a PLC unit, for TinyGo
// and for a web page (GOOS=js) alike.
//
// It writes what git reads: a bare repository of loose objects (blobs,
// trees, commits, annotated tags) and its references, which git clones,
// logs, diffs and pushes as any other (`git clone /path/to/repo.git`), and
// a dumb-HTTP server can serve as files. It reads back what it wrote. It
// does not read packs, so a repository git has repacked (`git gc`) is
// refused by Read rather than misread.
//
// Bundle writes a repository's references and objects as a git bundle
// (`git clone x.bundle`): the way to hand the history out of a host
// without files, such as a browser.
//
// Every object is identified by its SHA-1, as git's default object format
// and every hosting service use.
package gitrepo

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Hash identifies an object: its SHA-1.
type Hash [20]byte

// Zero is no object (an unborn branch).
var Zero Hash

func (h Hash) String() string { return hex.EncodeToString(h[:]) }

// IsZero reports whether h is Zero.
func (h Hash) IsZero() bool { return h == Zero }

// ParseHash reads 40 hex digits.
func ParseHash(s string) (Hash, error) {
	var h Hash
	if len(s) != 40 {
		return h, fmt.Errorf("gitrepo: %q is not a hash", s)
	}
	if _, err := hex.Decode(h[:], []byte(s)); err != nil {
		return h, fmt.Errorf("gitrepo: %q is not a hash", s)
	}
	return h, nil
}

// Object types.
const (
	TypeCommit = "commit"
	TypeTree   = "tree"
	TypeBlob   = "blob"
	TypeTag    = "tag"
)

// Errors.
var (
	ErrNotFound = errors.New("gitrepo: no such object or reference")
	ErrPacked   = errors.New("gitrepo: the repository has packed objects (git gc); gitrepo reads loose objects only")
)

// Storage holds a repository's files by slash path ("objects/ab/cd...",
// "refs/heads/main"). DirStorage keeps them in a directory, MemStorage in
// memory (a browser's page, tests).
type Storage interface {
	// ReadFile returns a file, or an error wrapping fs.ErrNotExist.
	ReadFile(name string) ([]byte, error)
	// WriteFile replaces a file whole (atomically where it can).
	WriteFile(name string, data []byte) error
	// List returns the names of the files under dir, at any depth, by
	// slash path from the repository's root; none when dir is absent.
	List(dir string) ([]string, error)
}

// Repo is a bare repository. Its methods may be called from several
// goroutines.
type Repo struct {
	st Storage
	mu sync.Mutex
}

// Init opens the repository in st, making it if it is empty: HEAD on
// refs/heads/main, a bare config.
func Init(st Storage) (*Repo, error) {
	r := &Repo{st: st}
	if _, err := st.ReadFile("HEAD"); err == nil {
		if names, _ := st.List("objects/pack"); slices.ContainsFunc(names, func(n string) bool { return strings.HasSuffix(n, ".pack") }) {
			return nil, ErrPacked
		}
		return r, nil
	} else if !notExist(err) {
		return nil, err
	}
	files := []struct{ name, data string }{
		{"config", "[core]\n\trepositoryformatversion = 0\n\tfilemode = false\n\tbare = true\n"},
		{"description", "Revisions kept by gitrepo.\n"},
		{"info/refs", ""},
		{"objects/info/packs", "\n"},
		{"HEAD", "ref: refs/heads/main\n"}, // last: its presence means made
	}
	for _, f := range files {
		if err := st.WriteFile(f.name, []byte(f.data)); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// header is an object's header: "<type> <size>\x00".
func header(typ string, n int) []byte { return []byte(typ + " " + strconv.Itoa(n) + "\x00") }

// HashObject is the hash of data as an object of typ.
func HashObject(typ string, data []byte) Hash {
	h := sha1.New()
	h.Write(header(typ, len(data)))
	h.Write(data)
	var out Hash
	copy(out[:], h.Sum(nil))
	return out
}

func objectPath(h Hash) string {
	s := h.String()
	return "objects/" + s[:2] + "/" + s[2:]
}

// WriteObject stores data as an object of typ and returns its hash. An
// object already there is not written again.
func (r *Repo) WriteObject(typ string, data []byte) (Hash, error) {
	h := HashObject(typ, data)
	name := objectPath(h)
	if _, err := r.st.ReadFile(name); err == nil {
		return h, nil
	}
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	z.Write(header(typ, len(data)))
	z.Write(data)
	if err := z.Close(); err != nil {
		return h, err
	}
	return h, r.st.WriteFile(name, b.Bytes())
}

// ReadObject returns an object's type and content.
func (r *Repo) ReadObject(h Hash) (typ string, data []byte, err error) {
	raw, err := r.st.ReadFile(objectPath(h))
	if notExist(err) {
		return "", nil, fmt.Errorf("%w: %s", ErrNotFound, h)
	} else if err != nil {
		return "", nil, err
	}
	z, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", nil, fmt.Errorf("gitrepo: object %s: %w", h, err)
	}
	all, err := io.ReadAll(z)
	if err != nil {
		return "", nil, fmt.Errorf("gitrepo: object %s: %w", h, err)
	}
	head, body, ok := bytes.Cut(all, []byte{0})
	typ, size, ok2 := strings.Cut(string(head), " ")
	if !ok || !ok2 || strconv.Itoa(len(body)) != size {
		return "", nil, fmt.Errorf("gitrepo: object %s is damaged", h)
	}
	if HashObject(typ, body) != h {
		return "", nil, fmt.Errorf("gitrepo: object %s does not match its hash", h)
	}
	return typ, body, nil
}

// WriteFiles stores files (by slash path) as blobs and trees and returns
// the root tree. Paths must be relative, clean and without "." or ".."
// parts; a path may not be both a file and a directory.
func (r *Repo) WriteFiles(files map[string][]byte) (Hash, error) {
	type dir struct {
		files map[string][]byte
		dirs  map[string]*dir
	}
	newDir := func() *dir { return &dir{files: map[string][]byte{}, dirs: map[string]*dir{}} }
	root := newDir()
	for name, data := range files {
		if name == "" || path.Clean(name) != name || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || name == ".." || name == "." || strings.Contains(name, "\x00") {
			return Zero, fmt.Errorf("gitrepo: %q is not a clean relative path", name)
		}
		parts := strings.Split(name, "/")
		if slices.Contains(parts, ".git") {
			return Zero, fmt.Errorf("gitrepo: %q names .git", name)
		}
		d := root
		for _, p := range parts[:len(parts)-1] {
			if _, clash := d.files[p]; clash {
				return Zero, fmt.Errorf("gitrepo: %q is a file and a directory", name)
			}
			if d.dirs[p] == nil {
				d.dirs[p] = newDir()
			}
			d = d.dirs[p]
		}
		base := parts[len(parts)-1]
		if d.dirs[base] != nil {
			return Zero, fmt.Errorf("gitrepo: %q is a file and a directory", name)
		}
		d.files[base] = data
	}
	var write func(d *dir) (Hash, error)
	write = func(d *dir) (Hash, error) {
		var entries []TreeEntry
		for name, data := range d.files {
			h, err := r.WriteObject(TypeBlob, data)
			if err != nil {
				return Zero, err
			}
			entries = append(entries, TreeEntry{Mode: ModeFile, Name: name, Hash: h})
		}
		for name, sub := range d.dirs {
			h, err := write(sub)
			if err != nil {
				return Zero, err
			}
			entries = append(entries, TreeEntry{Mode: ModeDir, Name: name, Hash: h})
		}
		return r.WriteObject(TypeTree, EncodeTree(entries))
	}
	return write(root)
}

// Tree entry modes.
const (
	ModeFile = "100644"
	ModeDir  = "40000"
)

// TreeEntry is one name in a tree.
type TreeEntry struct {
	Mode, Name string
	Hash       Hash
}

// EncodeTree writes entries in git's order (a directory sorts as if its
// name ended in "/").
func EncodeTree(entries []TreeEntry) []byte {
	key := func(e TreeEntry) string {
		if e.Mode == ModeDir {
			return e.Name + "/"
		}
		return e.Name
	}
	slices.SortFunc(entries, func(a, b TreeEntry) int { return strings.Compare(key(a), key(b)) })
	var b bytes.Buffer
	for _, e := range entries {
		b.WriteString(e.Mode + " " + e.Name + "\x00")
		b.Write(e.Hash[:])
	}
	return b.Bytes()
}

// DecodeTree reads a tree's entries.
func DecodeTree(data []byte) ([]TreeEntry, error) {
	var out []TreeEntry
	for len(data) > 0 {
		head, rest, ok := bytes.Cut(data, []byte{0})
		mode, name, ok2 := strings.Cut(string(head), " ")
		if !ok || !ok2 || len(rest) < 20 {
			return nil, errors.New("gitrepo: damaged tree")
		}
		var h Hash
		copy(h[:], rest[:20])
		out = append(out, TreeEntry{Mode: mode, Name: name, Hash: h})
		data = rest[20:]
	}
	return out, nil
}

// ReadFiles returns the files of a tree (or of a commit's tree) by slash
// path.
func (r *Repo) ReadFiles(h Hash) (map[string][]byte, error) {
	typ, data, err := r.ReadObject(h)
	if err != nil {
		return nil, err
	}
	if typ == TypeCommit {
		c, err := DecodeCommit(data)
		if err != nil {
			return nil, err
		}
		return r.ReadFiles(c.Tree)
	}
	if typ != TypeTree {
		return nil, fmt.Errorf("gitrepo: %s is a %s, not a tree", h, typ)
	}
	out := map[string][]byte{}
	var walk func(prefix string, data []byte) error
	walk = func(prefix string, data []byte) error {
		entries, err := DecodeTree(data)
		if err != nil {
			return err
		}
		for _, e := range entries {
			typ, body, err := r.ReadObject(e.Hash)
			if err != nil {
				return err
			}
			switch {
			case e.Mode == ModeDir && typ == TypeTree:
				if err := walk(prefix+e.Name+"/", body); err != nil {
					return err
				}
			case typ == TypeBlob:
				out[prefix+e.Name] = body
			}
		}
		return nil
	}
	return out, walk("", data)
}

// Signature is who made a commit or tag, and when.
type Signature struct {
	Name, Email string
	When        time.Time
}

func (s Signature) encode() string {
	clean := func(v string) string {
		return strings.Map(func(r rune) rune {
			if r == '<' || r == '>' || r == '\n' || r == '\r' || r == 0 {
				return -1
			}
			return r
		}, strings.TrimSpace(v))
	}
	_, off := s.When.Zone()
	sign := '+'
	if off < 0 {
		sign, off = '-', -off
	}
	return fmt.Sprintf("%s <%s> %d %c%02d%02d", clean(s.Name), clean(s.Email), s.When.Unix(), sign, off/3600, off%3600/60)
}

func parseSignature(s string) (Signature, error) {
	lt, gt := strings.IndexByte(s, '<'), strings.LastIndexByte(s, '>')
	if lt < 0 || gt < lt {
		return Signature{}, fmt.Errorf("gitrepo: signature %q", s)
	}
	f := strings.Fields(s[gt+1:])
	if len(f) != 2 || len(f[1]) != 5 {
		return Signature{}, fmt.Errorf("gitrepo: signature %q", s)
	}
	sec, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil {
		return Signature{}, fmt.Errorf("gitrepo: signature %q", s)
	}
	hh, _ := strconv.Atoi(f[1][1:3])
	mm, _ := strconv.Atoi(f[1][3:5])
	off := hh*3600 + mm*60
	if f[1][0] == '-' {
		off = -off
	}
	loc := time.FixedZone("", off)
	if off == 0 {
		loc = time.UTC
	}
	return Signature{Name: strings.TrimSpace(s[:lt]), Email: s[lt+1 : gt], When: time.Unix(sec, 0).In(loc)}, nil
}

// Commit is a commit object.
type Commit struct {
	Tree              Hash
	Parents           []Hash
	Author, Committer Signature
	Message           string
}

// Encode is the commit as git stores it.
func (c Commit) Encode() []byte {
	var b strings.Builder
	b.WriteString("tree " + c.Tree.String() + "\n")
	for _, p := range c.Parents {
		b.WriteString("parent " + p.String() + "\n")
	}
	b.WriteString("author " + c.Author.encode() + "\n")
	b.WriteString("committer " + c.Committer.encode() + "\n\n")
	b.WriteString(message(c.Message))
	return []byte(b.String())
}

// message ends a message with one newline, without carriage returns.
func message(m string) string {
	m = strings.TrimRight(strings.ReplaceAll(m, "\r\n", "\n"), "\n ")
	return m + "\n"
}

// DecodeCommit reads a commit object.
func DecodeCommit(data []byte) (Commit, error) {
	head, msg, _ := strings.Cut(string(data), "\n\n")
	c := Commit{Message: msg}
	for line := range strings.SplitSeq(head, "\n") {
		k, v, _ := strings.Cut(line, " ")
		var err error
		switch k {
		case "tree":
			c.Tree, err = ParseHash(v)
		case "parent":
			var p Hash
			p, err = ParseHash(v)
			c.Parents = append(c.Parents, p)
		case "author":
			c.Author, err = parseSignature(v)
		case "committer":
			c.Committer, err = parseSignature(v)
		}
		if err != nil {
			return c, err
		}
	}
	return c, nil
}

// WriteCommit stores a commit.
func (r *Repo) WriteCommit(c Commit) (Hash, error) { return r.WriteObject(TypeCommit, c.Encode()) }

// ReadCommit reads a commit.
func (r *Repo) ReadCommit(h Hash) (Commit, error) {
	typ, data, err := r.ReadObject(h)
	if err != nil {
		return Commit{}, err
	}
	if typ != TypeCommit {
		return Commit{}, fmt.Errorf("gitrepo: %s is a %s, not a commit", h, typ)
	}
	return DecodeCommit(data)
}

// Tag is an annotated tag object.
type Tag struct {
	Object  Hash
	Type    string // of Object: TypeCommit
	Name    string
	Tagger  Signature
	Message string
}

// WriteTag stores an annotated tag object (not its reference: SetRef).
func (r *Repo) WriteTag(t Tag) (Hash, error) {
	if t.Type == "" {
		t.Type = TypeCommit
	}
	data := "object " + t.Object.String() + "\ntype " + t.Type + "\ntag " + t.Name + "\ntagger " + t.Tagger.encode() + "\n\n" + message(t.Message)
	return r.WriteObject(TypeTag, []byte(data))
}

// Trailer returns the value of the last "key: value" line of a commit or
// tag message, as git's trailers ("Beehive-Version: 12").
func Trailer(msg, key string) (string, bool) {
	lines := strings.Split(strings.TrimRight(msg, "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(lines[i], ":"); ok && strings.EqualFold(strings.TrimSpace(k), key) {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// validRef: refs/heads/... or refs/tags/..., git's rules for the rest
// (git check-ref-format), kept strict.
func validRef(name string) bool {
	if !strings.HasPrefix(name, "refs/heads/") && !strings.HasPrefix(name, "refs/tags/") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return !strings.ContainsAny(name, " ~^:?*[\\\x7f") && !strings.Contains(name, "..") && !strings.Contains(name, "@{") &&
		!strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 })
}

// ValidRef reports whether gitrepo takes name as a reference.
func ValidRef(name string) bool { return validRef(name) }

// Ref returns a reference's object, or ErrNotFound.
func (r *Repo) Ref(name string) (Hash, error) {
	if !validRef(name) {
		return Zero, fmt.Errorf("gitrepo: %q is not a reference", name)
	}
	b, err := r.st.ReadFile(name)
	if notExist(err) {
		if h, ok := r.packedRef(name); ok {
			return h, nil
		}
		return Zero, fmt.Errorf("%w: %s", ErrNotFound, name)
	} else if err != nil {
		return Zero, err
	}
	return ParseHash(strings.TrimSpace(string(b)))
}

// packedRef reads a reference git packed (git pack-refs, git gc).
func (r *Repo) packedRef(name string) (Hash, bool) {
	b, err := r.st.ReadFile("packed-refs")
	if err != nil {
		return Zero, false
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if h, n, ok := strings.Cut(strings.TrimSpace(line), " "); ok && n == name {
			if v, err := ParseHash(h); err == nil {
				return v, true
			}
		}
	}
	return Zero, false
}

// SetRef points a reference at h and refreshes info/refs (dumb HTTP).
func (r *Repo) SetRef(name string, h Hash) error {
	if !validRef(name) {
		return fmt.Errorf("gitrepo: %q is not a reference", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.st.WriteFile(name, []byte(h.String()+"\n")); err != nil {
		return err
	}
	return r.writeInfoRefs()
}

// Refs returns every reference and its object.
func (r *Repo) Refs() (map[string]Hash, error) {
	out := map[string]Hash{}
	if b, err := r.st.ReadFile("packed-refs"); err == nil {
		for line := range strings.SplitSeq(string(b), "\n") {
			if h, n, ok := strings.Cut(strings.TrimSpace(line), " "); ok && validRef(n) {
				if v, err := ParseHash(h); err == nil {
					out[n] = v
				}
			}
		}
	}
	names, err := r.st.List("refs")
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if !validRef(n) {
			continue
		}
		b, err := r.st.ReadFile(n)
		if err != nil {
			return nil, err
		}
		if h, err := ParseHash(strings.TrimSpace(string(b))); err == nil {
			out[n] = h
		}
	}
	return out, nil
}

// writeInfoRefs writes info/refs: each reference, and each annotated tag's
// object as "<tag>^{}", as git update-server-info does.
func (r *Repo) writeInfoRefs() error {
	refs, err := r.Refs()
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, n := range slices.Sorted(func(yield func(string) bool) {
		for k := range refs {
			if !yield(k) {
				return
			}
		}
	}) {
		h := refs[n]
		b.WriteString(h.String() + "\t" + n + "\n")
		if typ, data, err := r.ReadObject(h); err == nil && typ == TypeTag {
			if obj, ok := strings.CutPrefix(string(data), "object "); ok && len(obj) >= 40 {
				b.WriteString(obj[:40] + "\t" + n + "^{}\n")
			}
		}
	}
	return r.st.WriteFile("info/refs", []byte(b.String()))
}

// Log returns the commits reachable from h by first parent, newest first,
// at most limit (0: all).
func (r *Repo) Log(h Hash, limit int) ([]Hash, []Commit, error) {
	var hs []Hash
	var cs []Commit
	for !h.IsZero() && (limit <= 0 || len(hs) < limit) {
		c, err := r.ReadCommit(h)
		if err != nil {
			return hs, cs, err
		}
		hs, cs = append(hs, h), append(cs, c)
		if len(c.Parents) == 0 {
			break
		}
		h = c.Parents[0]
	}
	return hs, cs, nil
}
