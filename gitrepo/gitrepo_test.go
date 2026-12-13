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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Known hashes, as `git hash-object` gives them.
func TestHashObject(t *testing.T) {
	if got := HashObject(TypeBlob, nil).String(); got != "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391" {
		t.Errorf("empty blob: %s", got)
	}
	if got := HashObject(TypeBlob, []byte("hello\n")).String(); got != "ce013625030ba8dba906f756967f9e9ca394464a" {
		t.Errorf("hello blob: %s", got)
	}
	if got := HashObject(TypeTree, nil).String(); got != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Errorf("empty tree: %s", got)
	}
}

func history(t *testing.T, r *Repo) (Hash, Hash) {
	t.Helper()
	when := time.Date(2026, 11, 18, 9, 30, 0, 0, time.FixedZone("", -5*3600))
	sig := Signature{Name: "Ann Engineer", Email: "ann@example.invalid", When: when}
	t1, err := r.WriteFiles(map[string][]byte{
		"project.json":              []byte("{\n  \"name\": \"Plant\"\n}\n"),
		"nodes/plc1/logic.json":     []byte("{}\n"),
		"nodes/plc1/logic.st":       []byte("PROGRAM Main\nVAR x : INT; END_VAR\nx := x + 1;\nEND_PROGRAM\n"),
		"nodes/plc1/library/a b.st": []byte("FUNCTION F : INT\nF := 1;\nEND_FUNCTION\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	c1, err := r.WriteCommit(Commit{Tree: t1, Author: sig, Committer: sig, Message: "First\n\nBeehive-Version: 1"})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := r.WriteFiles(map[string][]byte{
		"project.json":          []byte("{\n  \"name\": \"Plant\"\n}\n"),
		"nodes/plc1/logic.json": []byte("{}\n"),
		"nodes/plc1/logic.st":   []byte("PROGRAM Main\nVAR x : INT; END_VAR\nx := x + 2;\nEND_PROGRAM\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sig.When = sig.When.Add(time.Hour)
	c2, err := r.WriteCommit(Commit{Tree: t2, Parents: []Hash{c1}, Author: sig, Committer: sig, Message: "Second\n\nBeehive-Version: 2"})
	if err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]Hash{"refs/heads/main": c2, "refs/tags/v1": c1, "refs/tags/v2": c2} {
		if err := r.SetRef(name, h); err != nil {
			t.Fatal(err)
		}
	}
	tag, err := r.WriteTag(Tag{Object: c2, Name: "deploy-1", Tagger: sig, Message: "Deployed by ann"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetRef("refs/tags/deploy-1", tag); err != nil {
		t.Fatal(err)
	}
	return c1, c2
}

func TestReadBack(t *testing.T) {
	r, err := Init(NewMemStorage(nil))
	if err != nil {
		t.Fatal(err)
	}
	c1, c2 := history(t, r)
	main, err := r.Ref("refs/heads/main")
	if err != nil || main != c2 {
		t.Fatalf("main = %s, %v", main, err)
	}
	hs, cs, err := r.Log(main, 0)
	if err != nil || len(hs) != 2 || hs[1] != c1 {
		t.Fatalf("log = %v, %v", hs, err)
	}
	if v, _ := Trailer(cs[0].Message, "beehive-version"); v != "2" {
		t.Errorf("trailer = %q", v)
	}
	if cs[0].Author.Name != "Ann Engineer" || !cs[0].Author.When.Equal(time.Date(2026, 11, 18, 15, 30, 0, 0, time.UTC)) {
		t.Errorf("author = %+v", cs[0].Author)
	}
	files, err := r.ReadFiles(c1)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 4 || !strings.Contains(string(files["nodes/plc1/logic.st"]), "x + 1") {
		t.Errorf("files = %v", files)
	}
	if _, err := r.WriteFiles(map[string][]byte{"../x": nil}); err == nil {
		t.Error("../x taken")
	}
	if _, err := r.WriteFiles(map[string][]byte{"a": nil, "a/b": nil}); err == nil {
		t.Error("a file and a directory taken")
	}
	if err := r.SetRef("refs/heads/a..b", c1); err == nil {
		t.Error("a..b taken")
	}
}

// git itself reads what gitrepo writes: fsck, log, diff, clone of the
// directory and of the bundle.
func TestGitReadsIt(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := filepath.Join(t.TempDir(), "repo.git")
	r, err := Init(DirStorage(dir))
	if err != nil {
		t.Fatal(err)
	}
	_, c2 := history(t, r)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("-C", dir, "fsck", "--strict", "--no-dangling")
	if out := run("-C", dir, "log", "--format=%H %an %s", "main"); !strings.HasPrefix(out, c2.String()+" Ann Engineer Second") {
		t.Errorf("log: %s", out)
	}
	if out := run("-C", dir, "diff", "v1", "v2", "--", "nodes/plc1/logic.st"); !strings.Contains(out, "-x := x + 1;") || !strings.Contains(out, "+x := x + 2;") {
		t.Errorf("diff: %s", out)
	}
	if out := run("-C", dir, "cat-file", "-p", "deploy-1"); !strings.Contains(out, "Deployed by ann") {
		t.Errorf("tag: %s", out)
	}
	work := filepath.Join(t.TempDir(), "work")
	run("clone", "-q", dir, work)
	if b, err := os.ReadFile(filepath.Join(work, "nodes", "plc1", "logic.st")); err != nil || !bytes.Contains(b, []byte("x + 2")) {
		t.Errorf("clone: %q %v", b, err)
	}

	var bundle bytes.Buffer
	if err := r.Bundle(&bundle); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "repo.bundle")
	if err := os.WriteFile(file, bundle.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	run("bundle", "verify", file)
	fromBundle := filepath.Join(t.TempDir(), "b")
	run("clone", "-q", file, fromBundle)
	if out := run("-C", fromBundle, "tag"); !strings.Contains(out, "deploy-1") || !strings.Contains(out, "v1") {
		t.Errorf("bundle tags: %s", out)
	}
	run("-C", fromBundle, "fsck", "--strict")
}
