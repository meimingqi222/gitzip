package main

import "testing"

func specFromLines(lines string) *ignoreSpec {
	return parseIgnoreSpec("/base", lines)
}

func TestIgnoreEval(t *testing.T) {
	cases := []struct {
		rules   string
		path    string
		isDir   bool
		ignored bool
	}{
		// Bare names match at any depth, including via a parent directory.
		{"forge", "forge", false, true},
		{"forge", "cmd/forge/main.go", false, true},
		// Anchored names only match at the spec base.
		{"/forge", "forge", false, true},
		{"/forge", "cmd/forge/main.go", false, false},
		{"/forge", "cmd/forge", true, false},
		// Directory-only patterns.
		{".forge-data/", ".forge-data/x.db", false, true},
		{".forge-data/", ".forge-data", true, true},
		{".forge-data/", ".forge-data", false, false},
		{"bin/", "bin/forge", false, true},
		{"bin/", "a/bin/forge", false, true},
		{"bin/", "bin", false, false},
		// Extension patterns.
		{"*.db", "a/b/c.db", false, true},
		{"*.db", "a.db-wal", false, false},
		{"*.db-wal", "a.db-wal", false, true},
		// Negation, basename form.
		{"*.log\n!keep.log", "x.log", false, true},
		{"*.log\n!keep.log", "keep.log", false, false},
		{"*.log\n!keep.log", "sub/keep.log", false, false},
		{"*.log\n!keep.log", "sub/x.log", false, true},
		// Negation under a wildcarded directory (dir itself not excluded).
		{"build/*\n!build/keep.txt", "build/keep.txt", false, false},
		{"build/*\n!build/keep.txt", "build/other.txt", false, true},
		{"build/*", "build/sub/f.txt", false, true},
		// Anchored vs basename.
		{"doc/*.txt", "doc/a.txt", false, true},
		{"doc/*.txt", "x/doc/a.txt", false, false},
		{"*.txt", "x/a.txt", false, true},
		// ** forms.
		{"**/foo", "foo", false, true},
		{"**/foo", "a/b/foo", false, true},
		{"a/**/b", "a/b", false, true},
		{"a/**/b", "a/x/y/b", false, true},
		{"a/**", "a/x/y.txt", false, true},
		{"**", "any/thing.txt", false, true},
		// Question mark and character class.
		{"file?.txt", "file1.txt", false, true},
		{"file?.txt", "file12.txt", false, false},
		{"[a-c].txt", "b.txt", false, true},
		{"[!a].txt", "b.txt", false, true},
		{"[!a].txt", "a.txt", false, false},
		// Comments and blank lines.
		{"# comment\n\nfoo", "foo", false, true},
		{"# comment\n\nfoo", "bar", false, false},
	}

	for _, tc := range cases {
		s := specFromLines(tc.rules)
		_, got := s.eval(tc.path, tc.isDir)
		if got != tc.ignored {
			t.Errorf("rules=%q path=%q isDir=%v: ignored=%v, want %v", tc.rules, tc.path, tc.isDir, got, tc.ignored)
		}
	}
}
