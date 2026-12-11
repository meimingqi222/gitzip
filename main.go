package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type cliOptions struct {
	output            string
	jobs              int
	level             int
	store             bool
	dryRun            bool
	verbose           bool
	noPrefix          bool
	noDefaultExcludes bool
	extraSegs         []string
}

type segFlag []string

func (s *segFlag) String() string { return strings.Join(*s, ",") }

func (s *segFlag) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			*s = append(*s, p)
		}
	}
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func runOne(input string, multiple bool, opts cliOptions) error {
	absRoot, err := filepath.Abs(input)
	if err != nil {
		return err
	}
	absRoot = filepath.Clean(absRoot)
	info, err := os.Stat(absRoot)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: not a directory", input)
	}
	base := filepath.Base(absRoot)
	if base == "." || base == string(filepath.Separator) {
		return fmt.Errorf("%s: cannot determine output name", input)
	}

	var outPath string
	if opts.output != "" {
		if multiple {
			return fmt.Errorf("-o can only be used with a single input directory")
		}
		outPath, err = filepath.Abs(opts.output)
		if err != nil {
			return err
		}
	} else {
		outPath = filepath.Join(filepath.Dir(absRoot), base+".zip")
	}

	segSet := map[string]bool{".git": true}
	if !opts.noDefaultExcludes {
		for _, s := range defaultExcludeSegs {
			segSet[s] = true
		}
	}
	for _, s := range opts.extraSegs {
		segSet[s] = true
	}

	entries, warnings, err := collect(absRoot, segSet, outPath, opts.jobs)
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if err != nil {
		return err
	}

	prefix := ""
	if !opts.noPrefix {
		prefix = base + "/"
	}

	if opts.dryRun {
		sizes, statWarnings := statEntries(entries, opts.jobs)
		for _, w := range statWarnings {
			fmt.Fprintln(os.Stderr, "warning:", w)
		}
		var total int64
		count := 0
		for i, e := range entries {
			if sizes[i] < 0 {
				continue
			}
			count++
			total += sizes[i]
			fmt.Printf("%s%s\n", prefix, e.arc)
		}
		fmt.Fprintf(os.Stderr, "dry-run: %d files, %s uncompressed; output would be %s\n", count, humanBytes(total), outPath)
		return nil
	}

	res, err := zipFiles(entries, outPath, prefix, opts.jobs, opts.level, opts.store, opts.verbose)
	if err != nil {
		return err
	}
	if res.Skipped > 0 {
		fmt.Fprintf(os.Stderr, "warning: skipped %d missing/directory entries\n", res.Skipped)
	}
	fmt.Printf("created %s (%d files, %s -> %s)\n", outPath, res.Files, humanBytes(res.Uncompressed), humanBytes(res.Compressed))
	return nil
}

func main() {
	var opts cliOptions
	var extra segFlag
	fs := flag.NewFlagSet("gitzip", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&opts.output, "o", "", "output zip file (single input only)")
	fs.StringVar(&opts.output, "output", "", "output zip file (single input only)")
	fs.IntVar(&opts.jobs, "j", 0, "parallel workers (default: number of CPUs)")
	fs.IntVar(&opts.jobs, "jobs", 0, "parallel workers (default: number of CPUs)")
	fs.IntVar(&opts.level, "level", -1, "deflate level: -1 default, 0..9 (use -store for no compression)")
	fs.BoolVar(&opts.store, "store", false, "store files without compression")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "list files and sizes to stdout, do not create a zip")
	fs.BoolVar(&opts.verbose, "v", false, "verbose progress")
	fs.BoolVar(&opts.verbose, "verbose", false, "verbose progress")
	fs.BoolVar(&opts.noPrefix, "no-prefix", false, "do not add a top-level folder prefix inside the zip")
	fs.BoolVar(&opts.noDefaultExcludes, "no-default-excludes", false, "do not exclude default build-artifact directory names")
	fs.Var(&extra, "exclude-seg", "additional directory name to exclude (comma-separated, repeatable)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: gitzip [flags] <folder>...\n\n")
		fs.PrintDefaults()
	}
	// Parse repeatedly so flags may appear before or after folder arguments:
	// each Parse call stops at the first positional argument.
	var inputs []string
	rest := os.Args[1:]
	for len(rest) > 0 {
		if rest[0] == "--" {
			inputs = append(inputs, rest[1:]...)
			break
		}
		if err := fs.Parse(rest); err != nil {
			os.Exit(2)
		}
		rem := fs.Args()
		if len(rem) == 0 {
			break
		}
		inputs = append(inputs, rem[0])
		rest = rem[1:]
	}
	if opts.jobs <= 0 {
		opts.jobs = runtime.NumCPU()
	}
	if opts.level < -1 || opts.level > 9 {
		fmt.Fprintln(os.Stderr, "gitzip: -level must be -1 or 0..9")
		os.Exit(2)
	}
	opts.extraSegs = extra

	if len(inputs) == 0 {
		inputs = []string{"."}
	}
	for _, in := range inputs {
		if err := runOne(in, len(inputs) > 1, opts); err != nil {
			fmt.Fprintln(os.Stderr, "gitzip:", err)
			os.Exit(1)
		}
	}
}
