package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// defaultExcludeSegs are directory names that are always treated as build
// artifacts on top of whatever .gitignore says.
var defaultExcludeSegs = []string{
	"node_modules", "target", "dist", "build", ".venv",
	"__pycache__", ".cache", ".next", ".nuxt", ".playwright-mcp",
}

type fileEntry struct {
	abs string
	arc string // path relative to the input root, slash-separated
}

type walker struct {
	root        string
	excludeSegs map[string]bool
	excludeAbs  string

	sem chan struct{}
	wg  sync.WaitGroup

	mu       sync.Mutex
	repos    map[string]bool
	specs    map[string]*ignoreSpec
	loose    []string
	warnings []string
}

func (w *walker) warnf(format string, args ...any) {
	w.mu.Lock()
	w.warnings = append(w.warnings, fmt.Sprintf(format, args...))
	w.mu.Unlock()
}

func (w *walker) repoList() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.repos))
	for r := range w.repos {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// insideRepo reports whether path is inside (or, when strict is false, equal
// to) any discovered repo root. When strict is true the repo root itself
// does not count.
func (w *walker) insideRepo(path string, strict bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for r := range w.repos {
		if path == r {
			if !strict {
				return true
			}
			continue
		}
		if strings.HasPrefix(path, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// looseIgnored evaluates path against the .gitignore specs found in loose
// (non-repo) ancestor directories, from the input root down to path's parent.
func (w *walker) looseIgnored(abs string, isDir bool) bool {
	parent := filepath.Dir(abs)
	var chain []string
	for d := parent; ; d = filepath.Dir(d) {
		chain = append([]string{d}, chain...)
		if d == w.root {
			break
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	ignored := false
	for _, a := range chain {
		w.mu.Lock()
		spec := w.specs[a]
		w.mu.Unlock()
		if spec == nil {
			continue
		}
		if w.insideRepo(a, true) { // strictly inside a repo: git decides there
			continue
		}
		rel, err := filepath.Rel(a, abs)
		if err != nil {
			continue
		}
		if m, dec := spec.eval(filepath.ToSlash(rel), isDir); m {
			ignored = dec
		}
	}
	return ignored
}

func (w *walker) spawn(dir string) {
	w.wg.Add(1)
	select {
	case w.sem <- struct{}{}:
		go func() {
			defer w.wg.Done()
			defer func() { <-w.sem }()
			w.walk(dir)
		}()
	default:
		w.walk(dir)
		w.wg.Done()
	}
}

func (w *walker) walk(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		w.warnf("read dir %s: %v", dir, err)
		return
	}
	// Mark repo roots before touching children so insideRepo is accurate.
	for _, e := range entries {
		if e.Name() == ".git" {
			w.mu.Lock()
			w.repos[dir] = true
			w.mu.Unlock()
			break
		}
	}
	for _, e := range entries {
		if e.Name() == ".gitignore" && !e.IsDir() {
			spec, err := loadIgnoreSpec(dir)
			if err != nil {
				w.warnf("read %s: %v", filepath.Join(dir, ".gitignore"), err)
			} else if spec != nil {
				w.mu.Lock()
				w.specs[dir] = spec
				w.mu.Unlock()
			}
			break
		}
	}
	for _, e := range entries {
		name := e.Name()
		if name == ".git" {
			continue
		}
		p := filepath.Join(dir, name)
		if p == w.excludeAbs {
			continue
		}
		if e.IsDir() {
			if w.excludeSegs[name] {
				continue
			}
			if !w.insideRepo(dir, false) && w.looseIgnored(p, true) {
				continue
			}
			w.spawn(p)
		} else {
			w.mu.Lock()
			w.loose = append(w.loose, p)
			w.mu.Unlock()
		}
	}
}

func segExcluded(parts []string, segs map[string]bool) bool {
	// Only directory components count; a file literally named e.g. "dist"
	// is kept.
	for _, p := range parts[:len(parts)-1] {
		if segs[p] {
			return true
		}
	}
	return false
}

// collect returns the files to archive under root. Files inside a git repo
// come from `git ls-files -co --exclude-standard` (run in parallel per
// repo); files outside any repo are filtered by the .gitignore specs found
// along the way plus the build-artifact segment list.
func collect(root string, excludeSegs map[string]bool, excludeAbs string, jobs int) ([]fileEntry, []string, error) {
	if jobs < 1 {
		jobs = 1
	}
	w := &walker{
		root:        root,
		excludeSegs: excludeSegs,
		excludeAbs:  excludeAbs,
		sem:         make(chan struct{}, jobs),
		repos:       map[string]bool{},
		specs:       map[string]*ignoreSpec{},
	}
	w.walk(root)
	w.wg.Wait()

	repos := w.repoList()
	var entries []fileEntry
	var mu sync.Mutex
	var firstErr error

	// Parallel per-repo file listing.
	type job struct{ idx int }
	jobCh := make(chan job)
	workers := jobs
	if len(repos) < workers {
		workers = len(repos)
	}
	var wg sync.WaitGroup
	var errOnce sync.Once
	for k := 0; k < workers; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobCh {
				repo := repos[j.idx]
				relRepo, _ := filepath.Rel(root, repo)
				// A repo ignored by a loose ancestor .gitignore (e.g.
				// forge/.forge-data/pilot-repo) is skipped wholesale.
				if repo != root && !w.insideRepo(repo, true) && w.looseIgnored(repo, true) {
					continue
				}
				cmd := exec.Command("git", "-C", repo, "ls-files", "-co", "--exclude-standard", "-z")
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if err != nil {
					msg := fmt.Sprintf("git ls-files in %s: %v (%s)", repo, err, strings.TrimSpace(stderr.String()))
					if repo == root {
						errOnce.Do(func() { firstErr = fmt.Errorf("%s", msg) })
					} else {
						w.warnf("%s", msg)
					}
					continue
				}
				var batch []fileEntry
				for _, f := range strings.Split(string(out), "\x00") {
					if f == "" {
						continue
					}
					parts := strings.Split(f, "/")
					if segExcluded(parts, excludeSegs) {
						continue
					}
					if parts[len(parts)-1] == ".DS_Store" {
						continue
					}
					abs := filepath.Join(repo, filepath.FromSlash(f))
					if abs == excludeAbs {
						continue
					}
					arc := f
					if relRepo != "." {
						arc = filepath.ToSlash(relRepo) + "/" + f
					}
					batch = append(batch, fileEntry{abs: abs, arc: arc})
				}
				mu.Lock()
				entries = append(entries, batch...)
				mu.Unlock()
			}
		}()
	}
	for i := range repos {
		jobCh <- job{idx: i}
	}
	close(jobCh)
	wg.Wait()
	if firstErr != nil {
		return nil, w.warnings, firstErr
	}

	// Loose files: everything found by the walk that is not inside a repo.
	for _, abs := range w.loose {
		if w.insideRepo(abs, false) {
			continue
		}
		if abs == excludeAbs {
			continue
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if segExcluded(parts, excludeSegs) || parts[len(parts)-1] == ".DS_Store" {
			continue
		}
		if w.looseIgnored(abs, false) {
			continue
		}
		entries = append(entries, fileEntry{abs: abs, arc: filepath.ToSlash(rel)})
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].arc < entries[j].arc })
	return entries, w.warnings, nil
}

// statEntries stats all entries in parallel. Sizes are -1 for entries that
// cannot be stated (missing files are reported as warnings).
func statEntries(entries []fileEntry, jobs int) ([]int64, []string) {
	sizes := make([]int64, len(entries))
	var mu sync.Mutex
	var warnings []string
	workers := jobs
	if len(entries) < workers {
		workers = len(entries)
	}
	if workers < 1 {
		workers = 1
	}
	idxCh := make(chan int)
	var wg sync.WaitGroup
	for k := 0; k < workers; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range idxCh {
				info, err := os.Stat(entries[i].abs)
				if err != nil {
					sizes[i] = -1
					mu.Lock()
					warnings = append(warnings, fmt.Sprintf("stat %s: %v", entries[i].abs, err))
					mu.Unlock()
					continue
				}
				if info.IsDir() {
					sizes[i] = -1
					mu.Lock()
					warnings = append(warnings, fmt.Sprintf("skip directory entry %s", entries[i].abs))
					mu.Unlock()
					continue
				}
				sizes[i] = info.Size()
			}
		}()
	}
	for i := range entries {
		idxCh <- i
	}
	close(idxCh)
	wg.Wait()
	return sizes, warnings
}
