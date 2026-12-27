// Package archive provides archive creation, inspection, verification, and safe extraction.
package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/flate"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const manifestName = "ZIPR-MANIFEST.json"

const (
	FormatZIP   = "zip"
	FormatTAR   = "tar"
	FormatTARGZ = "tar.gz"
	FormatGZIP  = "gzip"
	Format7Z    = "7z"
	FormatRAR   = "rar"
)

type Options struct {
	Root, Destination          string
	IgnoreFile                 string
	IgnoreFileDisabled         bool
	Exclude, Include           []string
	Compression                string
	Level                      int
	DryRun, Manifest, Checksum bool
	Format                     string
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

type ListOptions struct {
	Archive          string
	Format           string
	MaxDownloadBytes int64
}
type VerifyOptions struct {
	Archive          string
	Format           string
	MaxDownloadBytes int64
}

func Plan(opts Options) ([]Entry, error) {
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, err
	}
	ruleRoot := root
	if info, e := os.Stat(root); e == nil && info.Mode().IsRegular() {
		ruleRoot = filepath.Dir(root)
	}
	ignoreFile := ""
	if !opts.IgnoreFileDisabled {
		ignoreFile = ignorePath(ruleRoot, opts.IgnoreFile)
	}
	rules, err := loadRules(ignoreFile, opts.Exclude)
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
	rootInfo, statErr := os.Stat(root)
	if statErr == nil && rootInfo.Mode().IsRegular() {
		name := filepath.Base(root)
		if !ignored(name, rules) && (len(opts.Include) == 0 || included(name, opts.Include)) {
			entries = append(entries, Entry{Name: name, Size: rootInfo.Size(), Modified: rootInfo.ModTime().UTC()})
		}
		return entries, nil
	}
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
	format, err := ResolveFormat(opts.Format, opts.Destination)
	if err != nil {
		if opts.Format == "" && !strings.Contains(err.Error(), "cannot determine archive format") {
			return Report{}, err
		}
		if opts.Format != "" {
			return Report{}, err
		}
		format = FormatZIP
	}
	if opts.Compression == "" && format == FormatZIP {
		opts.Compression = "deflate"
	}
	if opts.Level != 0 && (opts.Level < 1 || opts.Level > 9) {
		return Report{}, fmt.Errorf("compression level must be 1 through 9")
	}
	if format == FormatZIP && opts.Compression != "deflate" && opts.Compression != "store" {
		return Report{}, fmt.Errorf("ZIP compression must be deflate or store")
	}
	if format != FormatZIP && opts.Compression != "" {
		return Report{}, fmt.Errorf("compression selection is only supported for ZIP")
	}
	entries, err := Plan(opts)
	if err != nil {
		return Report{}, err
	}
	if opts.Manifest && (format == FormatGZIP || format == FormatRAR) {
		return Report{}, fmt.Errorf("manifest is not supported for %s archives", format)
	}
	if opts.Manifest {
		for _, entry := range entries {
			if entry.Name == manifestName {
				return Report{}, fmt.Errorf("cannot embed manifest: %s already exists in source", manifestName)
			}
		}
	}
	report := Report{Archive: opts.Destination, Files: len(entries), Entries: entries}
	for _, e := range entries {
		report.Bytes += e.Size
	}
	if opts.DryRun {
		return report, nil
	}
	dst, err := filepath.Abs(opts.Destination)
	if err != nil {
		return report, err
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return report, err
	}
	switch format {
	case FormatZIP:
		err = createZIP(opts, entries, dst)
	case FormatTAR, FormatTARGZ:
		err = createTar(opts, entries, dst, format == FormatTARGZ)
	case FormatGZIP:
		err = createGZIP(opts, entries, dst)
	case Format7Z:
		err = create7z(opts, entries, dst)
	case FormatRAR:
		return report, fmt.Errorf("RAR creation is not supported")
	}
	if err != nil {
		return report, err
	}
	if opts.Checksum {
		report.SHA256, err = checksum(dst)
		if err != nil {
			return report, err
		}
		if err = os.WriteFile(dst+".sha256", []byte(report.SHA256+"  "+filepath.Base(dst)+"\n"), 0644); err != nil {
			return report, err
		}
	}
	return report, nil
}

func createZIP(opts Options, entries []Entry, dst string) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".zipr-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	zw := zip.NewWriter(tmp)
	if opts.Compression == "deflate" {
		level := opts.Level
		if level == 0 {
			level = -1
		}
		zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return newDeflater(w, level) })
	}
	for _, entry := range entries {
		if err = addZIPFile(zw, opts.Root, entry, opts.Compression); err != nil {
			break
		}
	}
	if err == nil && opts.Manifest {
		err = addManifestZIP(zw, entries)
	}
	ze, fe := zw.Close(), tmp.Close()
	if err != nil {
		return err
	}
	if ze != nil {
		return ze
	}
	if fe != nil {
		return fe
	}
	return os.Rename(name, dst)
}
func addZIPFile(zw *zip.Writer, root string, e Entry, compression string) error {
	full := sourcePath(root, e.Name)
	info, err := os.Stat(full)
	if err != nil {
		return err
	}
	h, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	h.Name = e.Name
	h.Method = zip.Deflate
	if compression == "store" {
		h.Method = zip.Store
	}
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	f, err := os.Open(full)
	if err != nil {
		return err
	}
	_, ce := io.Copy(w, f)
	closeErr := f.Close()
	if ce != nil {
		return ce
	}
	return closeErr
}
func addManifestZIP(zw *zip.Writer, entries []Entry) error {
	payload, err := json.MarshalIndent(manifest{Created: time.Now().UTC(), Files: entries}, "", "  ")
	if err != nil {
		return err
	}
	w, err := zw.Create(manifestName)
	if err != nil {
		return err
	}
	_, err = w.Write(payload)
	return err
}

func createTar(opts Options, entries []Entry, dst string, compressed bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".zipr-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	var out io.Writer = tmp
	var gz *gzip.Writer
	if compressed {
		gz = gzip.NewWriter(tmp)
		out = gz
	}
	tw := tar.NewWriter(out)
	for _, e := range entries {
		full := sourcePath(opts.Root, e.Name)
		info, x := os.Stat(full)
		if x != nil {
			err = x
			break
		}
		h, x := tar.FileInfoHeader(info, "")
		if x != nil {
			err = x
			break
		}
		h.Name = e.Name
		if x = tw.WriteHeader(h); x != nil {
			err = x
			break
		}
		f, x := os.Open(full)
		if x != nil {
			err = x
			break
		}
		_, x = io.Copy(tw, f)
		ce := f.Close()
		if x != nil {
			err = x
			break
		}
		if ce != nil {
			err = ce
			break
		}
	}
	if err == nil && opts.Manifest {
		payload, x := json.MarshalIndent(manifest{Created: time.Now().UTC(), Files: entries}, "", "  ")
		if x == nil {
			h := &tar.Header{Name: manifestName, Mode: 0644, Size: int64(len(payload)), ModTime: time.Now()}
			x = tw.WriteHeader(h)
			if x == nil {
				_, x = tw.Write(payload)
			}
		}
		err = x
	}
	te := tw.Close()
	if compressed {
		ge := gz.Close()
		if err == nil {
			err = ge
		}
	}
	fe := tmp.Close()
	if err == nil {
		err = te
	}
	if err == nil {
		err = fe
	}
	if err != nil {
		return err
	}
	return os.Rename(name, dst)
}
func createGZIP(opts Options, entries []Entry, dst string) error {
	if len(entries) != 1 {
		return fmt.Errorf("GZIP creation requires exactly one included file")
	}
	src := sourcePath(opts.Root, entries[0].Name)
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".zipr-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	gz := gzip.NewWriter(tmp)
	gz.Name = filepath.Base(entries[0].Name)
	_, err = io.Copy(gz, in)
	ge := gz.Close()
	fe := tmp.Close()
	if err == nil {
		err = ge
	}
	if err == nil {
		err = fe
	}
	if err != nil {
		return err
	}
	return os.Rename(name, dst)
}

func List(file string) ([]Entry, error) { return ListWithOptions(ListOptions{Archive: file}) }
func ListWithOptions(opts ListOptions) ([]Entry, error) {
	file, cleanup, err := resolveInput(opts.Archive, opts.MaxDownloadBytes)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	format, err := ResolveFormat(opts.Format, opts.Archive)
	if err != nil {
		return nil, err
	}
	switch format {
	case FormatZIP:
		return listZIP(file)
	case FormatTAR:
		return listTar(file, false)
	case FormatTARGZ:
		return listTar(file, true)
	case FormatGZIP:
		return listGZIP(file, opts.Archive)
	case Format7Z, FormatRAR:
		return listExternal(file, format)
	default:
		return nil, fmt.Errorf("unsupported archive format %q", format)
	}
}
func listZIP(file string) ([]Entry, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	out := make([]Entry, 0, len(z.File))
	for _, f := range z.File {
		out = append(out, Entry{Name: f.Name, Size: int64(f.UncompressedSize64), Modified: f.Modified})
	}
	return out, nil
}
func listTar(file string, compressed bool) ([]Entry, error) {
	r, closeFn, err := openTar(file, compressed)
	if err != nil {
		return nil, err
	}
	defer closeFn()
	tr := tar.NewReader(r)
	var out []Entry
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return nil, fmt.Errorf("unsupported tar entry type for %q", h.Name)
		}
		out = append(out, Entry{Name: h.Name, Size: h.Size, Modified: h.ModTime})
	}
	return out, nil
}
func listGZIP(file string, archiveName string) ([]Entry, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	n, err := io.Copy(io.Discard, gz)
	if err != nil {
		return nil, err
	}
	name := gz.Name
	if name == "" {
		name = archiveBaseName(archiveName)
	}
	return []Entry{{Name: filepath.Base(name), Size: n, Modified: gz.ModTime}}, nil
}

func Verify(file string) (int, error) { return VerifyWithOptions(VerifyOptions{Archive: file}) }
func VerifyWithOptions(opts VerifyOptions) (int, error) {
	path, cleanup, err := resolveInput(opts.Archive, opts.MaxDownloadBytes)
	if err != nil {
		return 0, err
	}
	defer cleanup()
	format, err := ResolveFormat(opts.Format, opts.Archive)
	if err != nil {
		return 0, err
	}
	switch format {
	case FormatZIP:
		z, e := zip.OpenReader(path)
		if e != nil {
			return 0, e
		}
		defer z.Close()
		n := 0
		buf := make([]byte, 128*1024)
		for _, f := range z.File {
			if f.FileInfo().IsDir() {
				continue
			}
			r, e := f.Open()
			if e != nil {
				return n, fmt.Errorf("open %s: %w", f.Name, e)
			}
			_, e = io.CopyBuffer(io.Discard, r, buf)
			ce := r.Close()
			if e != nil {
				return n, fmt.Errorf("verify %s: %w", f.Name, e)
			}
			if ce != nil {
				return n, ce
			}
			n++
		}
		return n, nil
	case FormatTAR, FormatTARGZ:
		entries, e := listTar(path, format == FormatTARGZ)
		if e != nil {
			return 0, e
		}
		return len(entries), nil
	case FormatGZIP:
		entries, e := listGZIP(path, opts.Archive)
		if e != nil {
			return 0, e
		}
		return len(entries), nil
	case Format7Z, FormatRAR:
		return verifyExternal(path, format)
	}
	return 0, fmt.Errorf("unsupported archive format %q", format)
}

type ExtractOptions struct {
	Archive, Destination string
	Overwrite            bool
	MaxFiles             int
	MaxBytes             int64
	Format               string
	MaxDownloadBytes     int64
}

func Extract(opts ExtractOptions) (int, error) {
	if opts.Destination == "" {
		return 0, fmt.Errorf("destination is required")
	}
	file, cleanup, err := resolveInput(opts.Archive, opts.MaxDownloadBytes)
	if err != nil {
		return 0, err
	}
	defer cleanup()
	format, err := ResolveFormat(opts.Format, opts.Archive)
	if err != nil {
		return 0, err
	}
	switch format {
	case FormatZIP:
		return extractZIP(opts, file)
	case FormatTAR:
		return extractTar(opts, file, false)
	case FormatTARGZ:
		return extractTar(opts, file, true)
	case FormatGZIP:
		return extractGZIP(opts, file)
	case Format7Z, FormatRAR:
		return extractExternal(opts, file, format)
	}
	return 0, fmt.Errorf("unsupported archive format %q", format)
}
func extractZIP(opts ExtractOptions, file string) (int, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return 0, err
	}
	defer z.Close()
	var count int
	var total int64
	for _, f := range z.File {
		entry := Entry{Name: f.Name, Size: int64(f.UncompressedSize64), Modified: f.Modified}
		if f.FileInfo().IsDir() {
			if _, e := safeDestination(opts.Destination, entry.Name); e != nil {
				return count, e
			}
			continue
		}
		if f.FileInfo().Mode()&os.ModeSymlink != 0 {
			return count, fmt.Errorf("symlink entry is not extracted: %q", f.Name)
		}
		count++
		total += entry.Size
		if e := checkLimits(count, total, opts.MaxFiles, opts.MaxBytes); e != nil {
			return count, e
		}
		src, e := f.Open()
		if e != nil {
			return count, e
		}
		e = writeEntry(opts, entry, src, f.Mode().Perm())
		ce := src.Close()
		if e != nil {
			return count, e
		}
		if ce != nil {
			return count, ce
		}
	}
	return count, nil
}
func extractTar(opts ExtractOptions, file string, compressed bool) (int, error) {
	r, closeFn, err := openTar(file, compressed)
	if err != nil {
		return 0, err
	}
	defer closeFn()
	tr := tar.NewReader(r)
	var count int
	var total int64
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return count, e
		}
		if h.Typeflag == tar.TypeDir {
			if _, e = safeDestination(opts.Destination, h.Name); e != nil {
				return count, e
			}
			continue
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return count, fmt.Errorf("unsupported tar entry type for %q", h.Name)
		}
		count++
		total += h.Size
		if e = checkLimits(count, total, opts.MaxFiles, opts.MaxBytes); e != nil {
			return count, e
		}
		if e = writeEntry(opts, Entry{Name: h.Name, Size: h.Size, Modified: h.ModTime}, tr, fs.FileMode(h.Mode)); e != nil {
			return count, e
		}
	}
	return count, nil
}
func extractGZIP(opts ExtractOptions, file string) (int, error) {
	if err := checkLimits(1, 0, opts.MaxFiles, opts.MaxBytes); err != nil {
		return 0, err
	}
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	name := gz.Name
	if name == "" {
		name = archiveBaseName(opts.Archive)
	}
	name = filepath.Base(name)
	stage, err := os.CreateTemp("", "zipr-gzip-*")
	if err != nil {
		return 0, err
	}
	stagePath := stage.Name()
	defer os.Remove(stagePath)
	var n int64
	if opts.MaxBytes > 0 {
		n, err = io.Copy(stage, io.LimitReader(gz, opts.MaxBytes+1))
	} else {
		n, err = io.Copy(stage, gz)
	}
	closeErr := stage.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return 0, err
	}
	if opts.MaxBytes > 0 && n > opts.MaxBytes {
		return 0, fmt.Errorf("archive exceeds byte limit (%d)", opts.MaxBytes)
	}
	entry := Entry{Name: name, Size: n, Modified: gz.ModTime}
	data, err := os.Open(stagePath)
	if err != nil {
		return 0, err
	}
	err = writeEntry(opts, entry, data, 0644)
	dataCloseErr := data.Close()
	if err == nil {
		err = dataCloseErr
	}
	if err != nil {
		return 0, err
	}
	return 1, nil
}
func openTar(file string, compressed bool) (io.Reader, func(), error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, func() {}, err
	}
	if !compressed {
		return f, func() { _ = f.Close() }, nil
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		_ = f.Close()
		return nil, func() {}, err
	}
	return gz, func() { _ = gz.Close(); _ = f.Close() }, nil
}
func safeDestination(root, name string) (string, error) {
	if name == "" || strings.Contains(name, "\\") || filepath.IsAbs(name) || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	clean := filepath.Clean(filepath.FromSlash(name))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes destination: %q", name)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(abs, clean)
	rel, err := filepath.Rel(abs, dst)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes destination: %q", name)
	}
	return dst, nil
}
func checkLimits(count int, total int64, maxFiles int, maxBytes int64) error {
	if maxFiles > 0 && count > maxFiles {
		return fmt.Errorf("archive exceeds file limit (%d)", maxFiles)
	}
	if maxBytes > 0 && total > maxBytes {
		return fmt.Errorf("archive exceeds byte limit (%d)", maxBytes)
	}
	return nil
}
func writeEntry(opts ExtractOptions, e Entry, src io.Reader, mode fs.FileMode) error {
	dest, err := safeDestination(opts.Destination, e.Name)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(opts.Destination)
	if err != nil {
		return err
	}
	if err = ensureSafeParents(root, filepath.Dir(dest)); err != nil {
		return err
	}
	if info, statErr := os.Lstat(dest); statErr == nil && info.IsDir() {
		return fmt.Errorf("destination is a directory: %s", dest)
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if !opts.Overwrite {
		if _, err = os.Lstat(dest); err == nil {
			return fmt.Errorf("destination exists: %s", dest)
		} else if !os.IsNotExist(err) {
			return err
		}
	} else {
		if info, statErr := os.Lstat(dest); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlink: %s", dest)
		} else if statErr != nil && !os.IsNotExist(statErr) {
			return statErr
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".zipr-extract-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err = tmp.Chmod(mode.Perm() & 0777); err != nil {
		tmp.Close()
		return err
	}
	var n int64
	if e.Size >= 0 {
		n, err = io.Copy(tmp, io.LimitReader(src, e.Size+1))
	} else {
		n, err = io.Copy(tmp, src)
	}
	ce := tmp.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if e.Size >= 0 && n != e.Size {
		return fmt.Errorf("size mismatch extracting %q", e.Name)
	}
	if !opts.Overwrite {
		if err = os.Link(tmpPath, dest); err != nil {
			if os.IsExist(err) {
				return fmt.Errorf("destination exists: %s", dest)
			}
			return err
		}
		return nil
	}
	if info, statErr := os.Lstat(dest); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to overwrite symlink: %s", dest)
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if err = os.Rename(tmpPath, dest); err != nil {
		return err
	}
	return nil
}

func ensureSafeParents(root, parent string) error {
	if err := os.MkdirAll(root, 0755); err != nil {
		return err
	}
	rel, err := filepath.Rel(root, parent)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path escapes destination")
	}
	current := root
	if info, err := os.Lstat(current); err != nil {
		return err
	} else if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("unsafe destination directory: %s", current)
	}
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if err := os.Mkdir(current, 0755); err != nil && !os.IsExist(err) {
			return err
		}
		info, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("unsafe destination directory: %s", current)
		}
	}
	return nil
}

func ResolveFormat(explicit, path string) (string, error) {
	if explicit != "" {
		f := strings.ToLower(strings.TrimPrefix(explicit, "."))
		if f == "tgz" {
			f = FormatTARGZ
		}
		if f == "gz" {
			f = FormatGZIP
		}
		switch f {
		case FormatZIP, FormatTAR, FormatTARGZ, FormatGZIP, Format7Z, FormatRAR:
			return f, nil
		default:
			return "", fmt.Errorf("unsupported format %q", explicit)
		}
	}
	name := strings.ToLower(path)
	if u, err := url.Parse(path); err == nil && u.Scheme != "" {
		name = strings.ToLower(u.Path)
	}
	switch {
	case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"):
		return FormatTARGZ, nil
	case strings.HasSuffix(name, ".zip"):
		return FormatZIP, nil
	case strings.HasSuffix(name, ".tar"):
		return FormatTAR, nil
	case strings.HasSuffix(name, ".gz"):
		return FormatGZIP, nil
	case strings.HasSuffix(name, ".7z"):
		return Format7Z, nil
	case strings.HasSuffix(name, ".rar"):
		return FormatRAR, nil
	default:
		return "", fmt.Errorf("cannot determine archive format from %q; specify -format", path)
	}
}

func sourcePath(root, name string) string {
	if info, err := os.Stat(root); err == nil && info.Mode().IsRegular() {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(name))
}

func archiveBaseName(input string) string {
	if u, err := url.Parse(input); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		input = u.Path
	}
	name := filepath.Base(input)
	if strings.EqualFold(filepath.Ext(name), ".gz") {
		name = name[:len(name)-3]
	}
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "gzip-data"
	}
	return name
}

func resolveInput(input string, max int64) (string, func(), error) {
	u, err := url.Parse(input)
	if err != nil {
		return "", func() {}, err
	}
	if u.Scheme == "" || u.Scheme == "file" {
		p := input
		if u.Scheme == "file" {
			p = u.Path
		}
		return p, func() {}, nil
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", func() {}, fmt.Errorf("unsupported archive URL scheme %q (use HTTP or HTTPS)", u.Scheme)
	}
	if max <= 0 {
		max = 2 << 30
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(input)
	if err != nil {
		return "", func() {}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return "", func() {}, fmt.Errorf("download archive: HTTP %s", resp.Status)
	}
	if resp.ContentLength > max {
		resp.Body.Close()
		return "", func() {}, fmt.Errorf("remote archive exceeds download limit (%d bytes)", max)
	}
	tmp, err := os.CreateTemp("", "zipr-download-*")
	if err != nil {
		resp.Body.Close()
		return "", func() {}, err
	}
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, max+1))
	ce := tmp.Close()
	be := resp.Body.Close()
	if err == nil {
		err = ce
	}
	if err == nil {
		err = be
	}
	if err == nil && n > max {
		err = fmt.Errorf("remote archive exceeds download limit (%d bytes)", max)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", func() {}, err
	}
	return tmp.Name(), func() { _ = os.Remove(tmp.Name()) }, nil
}

func externalTool() (string, error) {
	for _, name := range []string{"7zz", "7z", "bsdtar"} {
		if p, e := exec.LookPath(name); e == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("this format requires 7zz, 7z, or bsdtar on PATH")
}
func listExternal(file, format string) ([]Entry, error) {
	tool, err := externalTool()
	if err != nil {
		return nil, err
	}
	var cmd *exec.Cmd
	if strings.Contains(filepath.Base(tool), "bsdtar") {
		cmd = exec.Command(tool, "-tf", file)
	} else {
		cmd = exec.Command(tool, "l", "-slt", "-ba", file)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list %s archive: %w", format, err)
	}
	var entries []Entry
	if strings.Contains(filepath.Base(tool), "bsdtar") {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if line != "" {
				entries = append(entries, Entry{Name: line})
			}
		}
		return entries, nil
	}
	var cur Entry
	have := false
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			if have && cur.Name != "" && !strings.HasSuffix(cur.Name, "/") {
				entries = append(entries, cur)
			}
			cur = Entry{}
			have = false
			continue
		}
		k, v, ok := strings.Cut(line, " = ")
		if !ok {
			continue
		}
		switch k {
		case "Path":
			cur.Name = v
			have = true
		case "Type":
			if v == "7z" || strings.HasPrefix(strings.ToLower(v), "rar") {
				cur.Name = ""
				have = false
			}
		case "Size":
			cur.Size, _ = strconv.ParseInt(v, 10, 64)
		case "Folder":
			if v == "+" {
				cur.Name = ""
			}
		}
	}
	if have && cur.Name != "" && !strings.HasSuffix(cur.Name, "/") {
		entries = append(entries, cur)
	}
	return entries, nil
}
func verifyExternal(file, format string) (int, error) {
	tool, err := externalTool()
	if err != nil {
		return 0, err
	}
	var cmd *exec.Cmd
	if strings.Contains(filepath.Base(tool), "bsdtar") {
		cmd = exec.Command(tool, "-tf", file)
	} else {
		cmd = exec.Command(tool, "t", file)
	}
	if out, e := cmd.CombinedOutput(); e != nil {
		return 0, fmt.Errorf("verify %s archive: %w: %s", format, e, strings.TrimSpace(string(out)))
	}
	entries, e := listExternal(file, format)
	return len(entries), e
}
func create7z(opts Options, entries []Entry, dst string) error {
	tool, err := externalTool()
	if err != nil {
		return err
	}
	if strings.Contains(filepath.Base(tool), "bsdtar") {
		return fmt.Errorf("7z creation requires 7z or 7zz (bsdtar backend is read-only for 7z)")
	}
	if len(entries) == 0 {
		return fmt.Errorf("cannot create an empty 7z archive")
	}
	if info, e := os.Stat(opts.Root); e == nil && info.Mode().IsRegular() {
		return fmt.Errorf("7z creation currently requires a source directory")
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".zipr-*.7z")
	if err != nil {
		return err
	}
	name := tmp.Name()
	tmp.Close()
	os.Remove(name)
	defer os.Remove(name)
	args := []string{"a", "-t7z", "-y", name, "--"}
	for _, e := range entries {
		args = append(args, e.Name)
	}
	cmd := exec.Command(tool, args...)
	cmd.Dir = opts.Root
	if out, e := cmd.CombinedOutput(); e != nil {
		return fmt.Errorf("create 7z archive: %w: %s", e, strings.TrimSpace(string(out)))
	}
	if opts.Manifest {
		payload, e := json.MarshalIndent(manifest{Created: time.Now().UTC(), Files: entries}, "", "  ")
		if e != nil {
			return e
		}
		if _, e = os.Lstat(filepath.Join(opts.Root, manifestName)); e == nil {
			return fmt.Errorf("cannot embed manifest: %s already exists in source", manifestName)
		}
		manifestDir, e := os.MkdirTemp("", "zipr-manifest-*")
		if e != nil {
			return e
		}
		defer os.RemoveAll(manifestDir)
		manifestPath := filepath.Join(manifestDir, manifestName)
		mf, e := os.Create(manifestPath)
		if e != nil {
			return e
		}
		if _, e = mf.Write(payload); e != nil {
			mf.Close()
			return e
		}
		if e = mf.Close(); e != nil {
			return e
		}
		manifestCmd := exec.Command(tool, "a", "-y", name, manifestName)
		manifestCmd.Dir = manifestDir
		if out, e := manifestCmd.CombinedOutput(); e != nil {
			return fmt.Errorf("embed manifest in 7z archive: %w: %s", e, strings.TrimSpace(string(out)))
		}
	}
	return os.Rename(name, dst)
}
func extractExternal(opts ExtractOptions, file, format string) (int, error) {
	entries, err := listExternal(file, format)
	if err != nil {
		return 0, err
	}
	var total int64
	for i, e := range entries {
		if _, err = safeDestination(opts.Destination, e.Name); err != nil {
			return i, err
		}
		total += e.Size
		if err = checkLimits(i+1, total, opts.MaxFiles, opts.MaxBytes); err != nil {
			return i + 1, err
		}
	}
	tool, err := externalTool()
	if err != nil {
		return 0, err
	}
	stage, err := os.MkdirTemp("", "zipr-extract-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(stage)
	var cmd *exec.Cmd
	if strings.Contains(filepath.Base(tool), "bsdtar") {
		cmd = exec.Command(tool, "-xf", file, "-C", stage, "--no-same-owner", "--no-same-permissions")
	} else {
		cmd = exec.Command(tool, "x", "-y", "-snl-", "-o"+stage, file)
	}
	if out, e := cmd.CombinedOutput(); e != nil {
		return 0, fmt.Errorf("extract %s archive: %w: %s", format, e, strings.TrimSpace(string(out)))
	}
	count := 0
	err = filepath.WalkDir(stage, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if path == stage {
			return nil
		}
		rel, e := filepath.Rel(stage, path)
		if e != nil {
			return e
		}
		name := filepath.ToSlash(rel)
		dest, e := safeDestination(opts.Destination, name)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink entry is not extracted: %q", name)
		}
		if d.IsDir() {
			return os.MkdirAll(dest, 0755)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported extracted file type: %q", name)
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		entry := Entry{Name: name, Size: info.Size(), Modified: info.ModTime()}
		e = writeEntry(opts, entry, f, info.Mode())
		ce := f.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
		count++
		return nil
	})
	return count, err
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
