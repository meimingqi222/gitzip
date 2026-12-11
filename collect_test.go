package main

import (
	"archive/zip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func initRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "init", "-q")
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	mustGit(t, dir, "add", "-A")
	mustGit(t, dir, "-c", "user.email=t@t.t", "-c", "user.name=t", "commit", "-qm", "init")
}

func arcSet(entries []fileEntry) map[string]bool {
	m := map[string]bool{}
	for _, e := range entries {
		m[e.arc] = true
	}
	return m
}

func TestCollectAndZip(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()

	// A git repo with ignored files, an untracked kept file, and a negated log.
	repo := filepath.Join(root, "repo")
	initRepo(t, repo)
	writeFile(t, filepath.Join(repo, ".gitignore"), "ignored.log\nbuild/\n*.log\n!kept.log\n")
	writeFile(t, filepath.Join(repo, "tracked.txt"), "tracked\n")
	writeFile(t, filepath.Join(repo, "ignored.log"), "ignored\n")
	writeFile(t, filepath.Join(repo, "kept.log"), "kept log\n")
	writeFile(t, filepath.Join(repo, "build", "out.txt"), "build output\n")
	writeFile(t, filepath.Join(repo, "node_modules", "junk.js"), "junk\n")
	commitAll(t, repo)
	writeFile(t, filepath.Join(repo, "new-untracked.txt"), "new\n")

	// A loose (non-repo) area with its own .gitignore.
	loose := filepath.Join(root, "loose")
	writeFile(t, filepath.Join(loose, ".gitignore"), ".forge-data/\n*.tmp\n")
	writeFile(t, filepath.Join(loose, "keep.txt"), "keep\n")
	writeFile(t, filepath.Join(loose, "skip.tmp"), "skip\n")
	writeFile(t, filepath.Join(loose, "中文名.txt"), "chinese name\n")

	// A nested repo under a loose-ignored directory: must be excluded.
	pilot := filepath.Join(loose, ".forge-data", "pilot")
	initRepo(t, pilot)
	writeFile(t, filepath.Join(pilot, "pilot.txt"), "pilot\n")
	commitAll(t, pilot)

	writeFile(t, filepath.Join(root, "root.txt"), "root\n")

	segs := map[string]bool{".git": true}
	for _, s := range defaultExcludeSegs {
		segs[s] = true
	}
	outPath := filepath.Join(filepath.Dir(root), "out.zip")
	entries, warnings, err := collect(root, segs, outPath, 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range warnings {
		t.Log("warning:", w)
	}
	got := arcSet(entries)

	want := []string{
		"repo/.gitignore",
		"repo/tracked.txt",
		"repo/kept.log",
		"repo/new-untracked.txt",
		"loose/.gitignore",
		"loose/keep.txt",
		"loose/中文名.txt",
		"root.txt",
	}
	for _, arc := range want {
		if !got[arc] {
			t.Errorf("missing expected file %q in %v", arc, got)
		}
	}
	notWant := []string{
		"repo/ignored.log",
		"repo/build/out.txt",
		"repo/node_modules/junk.js",
		"loose/skip.tmp",
		"loose/.forge-data/pilot/pilot.txt",
	}
	for _, arc := range notWant {
		if got[arc] {
			t.Errorf("unexpected file %q included", arc)
		}
	}

	// ZIP round-trip: names must carry the prefix and decode correctly.
	zipPath := filepath.Join(t.TempDir(), "out.zip")
	res, err := zipFiles(entries, zipPath, "proj/", 4, -1, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != len(want) {
		t.Errorf("zipFiles reported %d files, want %d", res.Files, len(want))
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	names := map[string]string{}
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "proj/") {
			t.Errorf("entry %q missing prefix", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		names[f.Name] = string(content)
	}
	if names["proj/repo/tracked.txt"] != "tracked\n" {
		t.Errorf("tracked.txt content = %q", names["proj/repo/tracked.txt"])
	}
	if _, ok := names["proj/loose/中文名.txt"]; !ok {
		t.Errorf("chinese-named entry missing or mojibake: %v", names)
	}
	for _, f := range zr.File {
		if f.Name == "proj/loose/中文名.txt" && f.Flags&0x800 == 0 {
			t.Errorf("chinese-named entry lacks UTF-8 flag (Flags=%#x)", f.Flags)
		}
	}
}
