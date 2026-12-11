package main

import (
	"archive/zip"
	"compress/flate"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type zipResult struct {
	Files        int
	Uncompressed int64
	Compressed   int64
	Skipped      int
}

type spooledEntry struct {
	arc       string
	method    uint16
	crc       uint32
	compSize  int64
	uncompSz  int64
	mode      os.FileMode
	modTime   time.Time
	spoolPath string
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// zipFiles compresses all entries in parallel. Each worker reads one file,
// computes its CRC32 and compressed stream, and spools the compressed bytes
// to a temporary file. A single goroutine then assembles the final ZIP with
// zip.CreateRaw, copying the pre-compressed streams in order. This keeps
// memory bounded regardless of file sizes while still compressing on all
// cores. The output file is only created during assembly, so an error
// leaves no partial ZIP behind.
func zipFiles(entries []fileEntry, outPath, prefix string, jobs, level int, store bool, verbose bool) (zipResult, error) {
	if jobs < 1 {
		jobs = 1
	}
	tmpDir, err := os.MkdirTemp("", "gitzip-*")
	if err != nil {
		return zipResult{}, err
	}
	defer os.RemoveAll(tmpDir)

	results := make([]*spooledEntry, len(entries))
	var skipped atomic.Int64
	var doneCount atomic.Int64
	var failed atomic.Bool
	var errOnce sync.Once
	var firstErr error
	fail := func(err error) {
		errOnce.Do(func() { firstErr = err })
		failed.Store(true)
	}

	idxCh := make(chan int)
	workers := jobs
	if len(entries) < workers {
		workers = len(entries)
	}
	if workers < 1 {
		workers = 1
	}
	var wg sync.WaitGroup
	for k := 0; k < workers; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range idxCh {
				if failed.Load() {
					continue
				}
				e := entries[idx]
				sp, err := spoolEntry(e, tmpDir, idx, level, store)
				if err != nil {
					if os.IsNotExist(err) {
						skipped.Add(1)
						continue
					}
					fail(fmt.Errorf("%s: %w", e.abs, err))
					continue
				}
				if sp == nil { // directory (e.g. submodule gitlink): skip
					skipped.Add(1)
					continue
				}
				results[idx] = sp
				if verbose {
					n := doneCount.Add(1)
					if n%250 == 0 || n == int64(len(entries)) {
						fmt.Fprintf(os.Stderr, "\rcompressed %d/%d files", n, len(entries))
					}
				} else {
					doneCount.Add(1)
				}
			}
		}()
	}
	for i := range entries {
		idxCh <- i
	}
	close(idxCh)
	wg.Wait()
	if verbose && len(entries) > 0 {
		fmt.Fprintln(os.Stderr)
	}
	if failed.Load() {
		return zipResult{}, firstErr
	}

	if parent := filepath.Dir(outPath); parent != "" {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return zipResult{}, err
		}
	}
	out, err := os.Create(outPath)
	if err != nil {
		return zipResult{}, err
	}
	assembled := false
	defer func() {
		out.Close()
		if !assembled {
			os.Remove(outPath)
		}
	}()

	zw := zip.NewWriter(out)
	var res zipResult
	for _, sp := range results {
		if sp == nil {
			continue
		}
		hdr := &zip.FileHeader{
			Name:               prefix + sp.arc,
			Method:             sp.method,
			Modified:           sp.modTime,
			CRC32:              sp.crc,
			CompressedSize64:   uint64(sp.compSize),
			UncompressedSize64: uint64(sp.uncompSz),
		}
		hdr.SetMode(sp.mode)
		// CreateRaw does not set the UTF-8 filename flag automatically;
		// without it, strict readers decode non-ASCII names as CP437.
		for i := 0; i < len(hdr.Name); i++ {
			if hdr.Name[i] >= 0x80 {
				hdr.Flags |= 0x800
				break
			}
		}
		w, err := zw.CreateRaw(hdr)
		if err != nil {
			zw.Close()
			return res, err
		}
		f, err := os.Open(sp.spoolPath)
		if err != nil {
			zw.Close()
			return res, err
		}
		_, copyErr := io.Copy(w, f)
		f.Close()
		if copyErr != nil {
			zw.Close()
			return res, copyErr
		}
		res.Files++
		res.Uncompressed += sp.uncompSz
	}
	if err := zw.Close(); err != nil {
		return res, err
	}
	if info, err := out.Stat(); err == nil {
		res.Compressed = info.Size()
	}
	res.Skipped = int(skipped.Load())
	assembled = true
	return res, nil
}

// spoolEntry compresses one file into a spool file. It returns (nil, nil)
// for directories so callers can skip them (submodule gitlinks show up in
// `git ls-files` output as directory paths).
func spoolEntry(e fileEntry, tmpDir string, idx int, level int, store bool) (*spooledEntry, error) {
	info, err := os.Stat(e.abs)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, nil
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	src, err := os.Open(e.abs)
	if err != nil {
		return nil, err
	}
	defer src.Close()

	spoolPath := filepath.Join(tmpDir, fmt.Sprintf("%06d.z", idx))
	dst, err := os.Create(spoolPath)
	if err != nil {
		return nil, err
	}
	defer dst.Close()

	hash := crc32.NewIEEE()
	sp := &spooledEntry{
		arc:       strings.ReplaceAll(e.arc, "\\", "/"),
		mode:      info.Mode(),
		modTime:   info.ModTime(),
		spoolPath: spoolPath,
	}
	count := &countingWriter{w: dst}
	var uncomp int64
	if store {
		sp.method = zip.Store
		uncomp, err = io.Copy(count, io.TeeReader(src, hash))
		if err != nil {
			return nil, err
		}
		sp.compSize = count.n
	} else {
		sp.method = zip.Deflate
		fw, err := flate.NewWriter(count, level)
		if err != nil {
			return nil, err
		}
		uncomp, err = io.Copy(fw, io.TeeReader(src, hash))
		closeErr := fw.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		sp.compSize = count.n
	}
	sp.uncompSz = uncomp
	sp.crc = hash.Sum32()
	return sp, nil
}
