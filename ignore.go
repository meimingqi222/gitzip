package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ignoreRule is a single parsed .gitignore pattern compiled to a regexp.
type ignoreRule struct {
	re      *regexp.Regexp
	negated bool
	dirOnly bool
}

// ignoreSpec is one .gitignore file. base is the directory containing it;
// every path evaluated against the spec is relative to base.
type ignoreSpec struct {
	base  string
	rules []ignoreRule
}

func loadIgnoreSpec(dir string) (*ignoreSpec, error) {
	b, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseIgnoreSpec(dir, string(b)), nil
}

func parseIgnoreSpec(base, content string) *ignoreSpec {
	s := &ignoreSpec{base: base}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		// Trailing spaces are ignored unless escaped with a backslash.
		for len(line) > 0 && line[len(line)-1] == ' ' && (len(line) < 2 || line[len(line)-2] != '\\') {
			line = line[:len(line)-1]
		}
		if line == "" {
			continue
		}
		negated := false
		switch {
		case strings.HasPrefix(line, "\\#"), strings.HasPrefix(line, "\\!"):
			line = line[1:]
		case strings.HasPrefix(line, "#"):
			continue
		case strings.HasPrefix(line, "!"):
			negated = true
			line = line[1:]
			if line == "" {
				continue
			}
		}
		dirOnly := false
		if strings.HasSuffix(line, "/") {
			dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if line == "" {
			continue
		}
		anchored := strings.Contains(line, "/")
		pat := strings.TrimPrefix(line, "/")
		if pat == "" {
			continue
		}
		var reStr string
		if anchored {
			reStr = "^" + globToRegex(pat) + "$"
		} else {
			reStr = "^(?:.*/)?" + globToRegex(pat) + "$"
		}
		re, err := regexp.Compile(reStr)
		if err != nil {
			continue
		}
		s.rules = append(s.rules, ignoreRule{re: re, negated: negated, dirOnly: dirOnly})
	}
	return s
}

// globToRegex converts one gitignore glob (already stripped of '!' and any
// trailing '/') to a regexp fragment. Supported: '*', '?', '[...]',
// '**' as a whole path component, and backslash escapes.
func globToRegex(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == '*':
			if i+1 < len(p) && p[i+1] == '*' {
				prevBoundary := i == 0 || p[i-1] == '/'
				j := i + 2
				nextSlash := j < len(p) && p[j] == '/'
				atEnd := j == len(p)
				if prevBoundary && nextSlash {
					// "**/" matches zero or more directories.
					b.WriteString(`(?:.*/)?`)
					i = j + 1
					continue
				}
				if prevBoundary && atEnd {
					// Trailing "**" (or the whole pattern): the preceding
					// '/' was already emitted literally, so ".*" covers
					// everything inside.
					b.WriteString(`.*`)
					i = j
					continue
				}
				b.WriteString(`[^/]*[^/]*`)
				i = j
				continue
			}
			b.WriteString(`[^/]*`)
			i++
		case c == '?':
			b.WriteString(`[^/]`)
			i++
		case c == '[':
			j := i + 1
			if j < len(p) && (p[j] == '!' || p[j] == '^') {
				j++
			}
			if j < len(p) && p[j] == ']' {
				j++
			}
			for j < len(p) && p[j] != ']' {
				j++
			}
			if j >= len(p) {
				b.WriteString(`\[`)
				i++
				continue
			}
			inner := p[i+1 : j]
			neg := false
			if strings.HasPrefix(inner, "!") || strings.HasPrefix(inner, "^") {
				neg = true
				inner = inner[1:]
			}
			b.WriteString("[")
			if neg {
				b.WriteString("^")
			}
			for k := 0; k < len(inner); {
				ch := inner[k]
				if ch == '\\' && k+1 < len(inner) {
					n := inner[k+1]
					if n == ']' || n == '\\' || n == '^' || n == '-' {
						b.WriteByte('\\')
					}
					b.WriteByte(n)
					k += 2
					continue
				}
				if ch == ']' || ch == '\\' || ch == '^' {
					b.WriteByte('\\')
				}
				b.WriteByte(ch)
				k++
			}
			b.WriteString("]")
			i = j + 1
		case c == '\\':
			if i+1 < len(p) {
				b.WriteString(regexp.QuoteMeta(string(p[i+1])))
				i += 2
			} else {
				b.WriteString(`\\`)
				i++
			}
		case strings.ContainsRune(`.+()|{}$^`, rune(c)):
			b.WriteByte('\\')
			b.WriteByte(c)
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// eval reports whether any rule in this spec matches rel (a slash-separated
// path relative to the spec's base) or one of its parent directories, and
// whether that match means "ignored". Following git, if a parent directory
// is excluded, deeper negations do not resurrect the path; a negation that
// matches the parent directory itself does.
func (s *ignoreSpec) eval(rel string, isDir bool) (matched, ignored bool) {
	if s == nil || rel == "" || rel == "." {
		return false, false
	}
	parts := strings.Split(rel, "/")
	cur := ""
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		prefixIsDir := !isLastNonEmpty(parts, i) || isDir
		m, dec := s.lastMatch(cur, prefixIsDir)
		if m {
			matched = true
			ignored = dec
			if dec && prefixIsDir && !isLastNonEmpty(parts, i) {
				return true, true
			}
		}
	}
	return matched, ignored
}

func isLastNonEmpty(parts []string, i int) bool {
	for j := i + 1; j < len(parts); j++ {
		if parts[j] != "" && parts[j] != "." {
			return false
		}
	}
	return true
}

func (s *ignoreSpec) lastMatch(path string, isDir bool) (bool, bool) {
	found := false
	dec := false
	for _, r := range s.rules {
		if r.dirOnly && !isDir {
			continue
		}
		if r.re.MatchString(path) {
			found = true
			dec = !r.negated
		}
	}
	return found, dec
}
