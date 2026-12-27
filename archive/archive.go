// Package archive provides source archive creation, inspection, verification,
// and safe extraction for ZIP files.
package archive

import (
	"archive/zip"
	"compress/flate"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const manifestName = "ZIPR-MANIFEST.json"

type Options struct {
	Root        string
	Destination string
	IgnoreFile  string
	Exclude     []string
	Include     []string
	Compression string // "deflate" or "store"
	Level       int    // flate level, 1 through 9; zero selects the default
	DryRun      bool
	Manifest    bool
	Checksum    bool
}

type Entry struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}
type Report struct {
	Archive string
	Files   int
	Bytes   int64
	Entries []Entry
	SHA256  string
}
type manifest struct {
	Created time.Time `json:"created"`
	Files   []Entry   `json:"files"`
}

func Plan(opts Options) ([]Entry, error) {
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, err
	}
	rules, err := loadRules(ignorePath(root, opts.IgnoreFile), opts.Exclude)
	if err != nil {
		return nil, err
	}
	destination := ""
	if opts.Destination != "" {
		destination, err = filepath.Abs(opts.Destination)
		if err != nil {
			return nil, err
		}
	}
	var entries []Entry
	err = filepath.WalkDir(root, func(file string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if file == root {
			return nil
		}
		rel, e := filepath.Rel(root, file)
		if e != nil {
			return e
		}
		name := filepath.ToSlash(rel)
		if file == destination || ignored(name, rules) {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if d.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		if len(opts.Include) > 0 && !included(name, opts.Include) {
			return nil
		}
		entries = append(entries, Entry{Name: name, Size: info.Size(), Modified: info.ModTime().UTC()})
		return nil
	})
	return entries, err
}

func Create(opts Options) (Report, error) {
	if opts.Root == "" {
		opts.Root = "."
	}
	if opts.Destination == "" {
		return Report{}, fmt.Errorf("destination is required")
	}
	if opts.Compression == "" {
		opts.Compression = "deflate"
	}
	if opts.Compression != "deflate" && opts.Compression != "store" {
		return Report{}, fmt.Errorf("compression must be deflate or store")
	}
	if opts.Level != 0 && (opts.Level < 1 || opts.Level > 9) {
		return Report{}, fmt.Errorf("compression level must be 1 through 9")
	}
	entries, err := Plan(opts)
	if err != nil {
		return Report{}, err
	}
	report := Report{Archive: opts.Destination, Files: len(entries), Entries: entries}
	for _, e := range entries {
		report.Bytes += e.Size
	}
	if opts.Manifest {
		entries = append(entries, Entry{Name: manifestName})
	}
	if opts.DryRun {
		return report, nil
	}
	dst, err := filepath.Abs(opts.Destination)
	if err != nil {
		return report, err
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return report, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".zipr-*.tmp")
	if err != nil {
		return report, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	zw := zip.NewWriter(tmp)
	if opts.Compression == "deflate" {
		level := opts.Level
		if level == 0 {
			level = -1
		}
		zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return newDeflater(w, level) })
	}
	for _, e := range entries {
		if e.Name == manifestName {
			continue
		}
		full := filepath.Join(opts.Root, filepath.FromSlash(e.Name))
		info, e2 := os.Stat(full)
		if e2 != nil {
			err = e2
			break
		}
		h, e2 := zip.FileInfoHeader(info)
		if e2 != nil {
			err = e2
			break
		}
		h.Name, h.Method = e.Name, zip.Deflate
		if opts.Compression == "store" {
			h.Method = zip.Store
		}
		w, e2 := zw.CreateHeader(h)
		if e2 != nil {
			err = e2
			break
		}
		f, e2 := os.Open(full)
		if e2 != nil {
			err = e2
			break
		}
		_, e2 = io.Copy(w, f)
		closeErr := f.Close()
		if e2 != nil {
			err = e2
			break
		}
		if closeErr != nil {
			err = closeErr
			break
		}
	}
	if err == nil && opts.Manifest {
		payload, e := json.MarshalIndent(manifest{Created: time.Now().UTC(), Files: report.Entries}, "", "  ")
		if e != nil {
			err = e
		} else {
			w, e := zw.Create(manifestName)
			if e != nil {
				err = e
			} else {
				_, err = w.Write(payload)
			}
		}
	}
	zipErr, fileErr := zw.Close(), tmp.Close()
	if err != nil {
		return report, err
	}
	if zipErr != nil {
		return report, zipErr
	}
	if fileErr != nil {
		return report, fileErr
	}
	if err = os.Rename(tmpName, dst); err != nil {
		return report, err
	}
	if opts.Checksum {
		report.SHA256, err = checksum(dst)
		if err != nil {
			return report, err
		}
		if err = os.WriteFile(dst+".sha256", []byte(report.SHA256+"  "+filepath.Base(dst)+"\n"), 0o644); err != nil {
			return report, err
		}
	}
	return report, nil
}

func List(file string) ([]Entry, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	entries := make([]Entry, 0, len(z.File))
	for _, f := range z.File {
		entries = append(entries, Entry{Name: f.Name, Size: int64(f.UncompressedSize64), Modified: f.Modified})
	}
	return entries, nil
}

func Verify(file string) (int, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return 0, err
	}
	defer z.Close()
	count := 0
	buf := make([]byte, 128*1024)
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		r, e := f.Open()
		if e != nil {
			return count, fmt.Errorf("open %s: %w", f.Name, e)
		}
		_, e = io.CopyBuffer(io.Discard, r, buf)
		ce := r.Close()
		if e != nil {
			return count, fmt.Errorf("verify %s: %w", f.Name, e)
		}
		if ce != nil {
			return count, ce
		}
		count++
	}
	return count, nil
}

type ExtractOptions struct {
	Archive, Destination string
	Overwrite            bool
	MaxFiles             int
	MaxBytes             int64
}

func Extract(opts ExtractOptions) (int, error) {
	if opts.Destination == "" {
		return 0, fmt.Errorf("destination is required")
	}
	z, err := zip.OpenReader(opts.Archive)
	if err != nil {
		return 0, err
	}
	defer z.Close()
	root, err := filepath.Abs(opts.Destination)
	if err != nil {
		return 0, err
	}
	var count int
	var total int64
	for _, f := range z.File {
		name := filepath.FromSlash(f.Name)
		if filepath.IsAbs(name) || strings.Contains(name, `\`) {
			return count, fmt.Errorf("unsafe archive path %q", f.Name)
		}
		dest := filepath.Join(root, filepath.Clean(name))
		rel, e := filepath.Rel(root, dest)
		if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return count, fmt.Errorf("path escapes destination: %q", f.Name)
		}
		if f.FileInfo().Mode()&os.ModeSymlink != 0 {
			return count, fmt.Errorf("symlink entry is not extracted: %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if e = os.MkdirAll(dest, 0o755); e != nil {
				return count, e
			}
			continue
		}
		count++
		total += int64(f.UncompressedSize64)
		if opts.MaxFiles > 0 && count > opts.MaxFiles {
			return count, fmt.Errorf("archive exceeds file limit (%d)", opts.MaxFiles)
		}
		if opts.MaxBytes > 0 && total > opts.MaxBytes {
			return count, fmt.Errorf("archive exceeds byte limit (%d)", opts.MaxBytes)
		}
		if e = os.MkdirAll(filepath.Dir(dest), 0o755); e != nil {
			return count, e
		}
		if !opts.Overwrite {
			if _, e = os.Lstat(dest); e == nil {
				return count, fmt.Errorf("destination exists: %s", dest)
			} else if !os.IsNotExist(e) {
				return count, e
			}
		}
		src, e := f.Open()
		if e != nil {
			return count, e
		}
		out, e := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, f.Mode().Perm()&0o777)
		if e != nil {
			_ = src.Close()
			return count, e
		}
		_, e = io.Copy(out, src)
		ce, se := out.Close(), src.Close()
		if e != nil {
			return count, e
		}
		if ce != nil {
			return count, ce
		}
		if se != nil {
			return count, se
		}
	}
	return count, nil
}

func ignorePath(root, file string) string {
	if file == "" {
		file = ".zipignore"
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, file)
	}
	return file
}
func included(name string, patterns []string) bool {
	ok := false
	for _, p := range patterns {
		p = strings.TrimPrefix(filepath.ToSlash(p), "/")
		match := false
		if strings.Contains(p, "/") {
			match = matchPath(p, name)
		} else {
			for _, part := range strings.Split(name, "/") {
				m, _ := filepath.Match(p, part)
				if m {
					match = true
					break
				}
			}
		}
		if match || p != "" && strings.HasPrefix(name, strings.TrimSuffix(p, "/")+"/") {
			ok = true
		}
	}
	return ok
}
func checksum(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func newDeflater(w io.Writer, level int) (io.WriteCloser, error) { return flate.NewWriter(w, level) }
