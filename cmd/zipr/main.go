package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/oarkflow/zipr/archive"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "zip", "create":
		err = create(os.Args[2:])
	case "list":
		err = list(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	case "unzip", "extract":
		err = extract(os.Args[2:])
	case "version":
		err = versionCommand(os.Stdout)
	case "build":
		err = buildCommand(os.Stdout)
	case "help", "-h", "--help":
		usage()
		return
	default:
		usage()
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "zipr:", err)
		os.Exit(1)
	}
}

// These variables can be overridden for release builds with -ldflags -X.
var version = "dev"
var build = ""

type buildMetadata struct {
	Version, Revision, Built, GoVersion, GOOS, GOARCH string
	Modified                                          bool
}

func currentBuildMetadata() buildMetadata {
	metadata := buildMetadata{Version: version, Revision: "unknown", GoVersion: runtime.Version(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" && info.Main.Version != "(devel)" && metadata.Version == "dev" {
			metadata.Version = info.Main.Version
		}
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				metadata.Revision = setting.Value
			case "vcs.modified":
				metadata.Modified = setting.Value == "true"
			case "GOOS":
				metadata.GOOS = setting.Value
			case "GOARCH":
				metadata.GOARCH = setting.Value
			}
		}
	}
	if metadata.Version == "dev" && metadata.Revision != "unknown" {
		revision := metadata.Revision
		if len(revision) > 12 {
			revision = revision[:12]
		}
		metadata.Version += "+" + revision
		if metadata.Modified {
			metadata.Version += ".dirty"
		}
	}
	metadata.Built = build
	if metadata.Built == "" {
		if executable, err := os.Executable(); err == nil {
			if info, err := os.Stat(executable); err == nil {
				metadata.Built = info.ModTime().UTC().Format(time.RFC3339Nano)
			}
		}
	}
	if metadata.Built == "" {
		metadata.Built = "unknown"
	}
	return metadata
}

func versionCommand(out io.Writer) error {
	_, err := fmt.Fprintf(out, "zipr %s\n", currentBuildMetadata().Version)
	return err
}

func buildCommand(out io.Writer) error {
	info := currentBuildMetadata()
	_, err := fmt.Fprintf(out, "Version: %s\nBuild: %s\nGo: %s\nTarget: %s/%s\n", info.Version, info.Built, info.GoVersion, info.GOOS, info.GOARCH)
	if err != nil {
		return err
	}
	if info.Revision != "unknown" {
		modified := "clean"
		if info.Modified {
			modified = "modified"
		}
		_, err = fmt.Fprintf(out, "Revision: %s (%s)\n", info.Revision, modified)
	}
	return err
}

func create(args []string) error {
	f := flag.NewFlagSet("create", flag.ContinueOnError)
	root := f.String("source", ".", "source directory")
	out := f.String("o", "", "output archive path (default: <source-directory>-archive.zip in current directory)")
	format := f.String("format", "", "archive format: zip, tar, tar.gz, gzip, or 7z (default inferred from output)")
	ignore := f.String("ignore", ".zipignore", "ignore file path, resolved from current directory; empty disables")
	exclude := f.String("exclude", "", "extra comma-separated ignore patterns")
	include := f.String("include", "", "only include comma-separated file or folder globs")
	compression := f.String("compression", "", "ZIP compression: deflate or store")
	level := f.Int("level", 0, "deflate level 1-9; 0 uses default")
	dry := f.Bool("dry-run", false, "show the planned files without writing")
	manifest := f.Bool("manifest", false, "embed ZIPR-MANIFEST.json")
	checksum := f.Bool("sha256", false, "write a .sha256 sidecar file")
	if err := f.Parse(args); err != nil {
		return err
	}
	output := *out
	if output == "" {
		var err error
		output, err = defaultOutputPath(*root)
		if err != nil {
			return err
		}
	}
	ignoreFile := *ignore
	if ignoreFile != "" {
		var err error
		ignoreFile, err = filepath.Abs(ignoreFile)
		if err != nil {
			return err
		}
	}
	r, err := archive.Create(archive.Options{Root: *root, Destination: output, IgnoreFile: ignoreFile, IgnoreFileDisabled: *ignore == "", Exclude: split(*exclude), Include: split(*include), Compression: *compression, Level: *level, DryRun: *dry, Manifest: *manifest, Checksum: *checksum, Format: *format})
	if err != nil {
		return err
	}
	if *dry {
		for _, e := range r.Entries {
			fmt.Printf("%10d  %s\n", e.Size, e.Name)
		}
	}
	fmt.Printf("%d files, %.1f MiB uncompressed -> %s\n", r.Files, float64(r.Bytes)/(1024*1024), r.Archive)
	if r.SHA256 != "" {
		fmt.Println("SHA-256:", r.SHA256)
	}
	return nil
}

func defaultOutputPath(source string) (string, error) {
	abs, err := filepath.Abs(source)
	if err != nil {
		return "", err
	}
	name := filepath.Base(filepath.Clean(abs))
	if name == "." || name == string(filepath.Separator) || name == "" {
		name = "archive"
	}
	return name + "-archive.zip", nil
}

func list(args []string) error {
	f := flag.NewFlagSet("list", flag.ContinueOnError)
	file := f.String("f", "", "ZIP path (required)")
	format := f.String("format", "", "archive format (default inferred from path or URL)")
	maxDownload := f.Int64("max-download-mib", 2048, "maximum remote archive download size in MiB; 0 uses the 2048 MiB default")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("list requires -f archive.zip")
	}
	entries, err := archive.ListWithOptions(archive.ListOptions{Archive: *file, Format: *format, MaxDownloadBytes: *maxDownload * 1024 * 1024})
	if err != nil {
		return err
	}
	for _, e := range entries {
		fmt.Printf("%10d  %s\n", e.Size, e.Name)
	}
	return nil
}

func verify(args []string) error {
	f := flag.NewFlagSet("verify", flag.ContinueOnError)
	file := f.String("f", "", "ZIP path (required)")
	format := f.String("format", "", "archive format (default inferred from path or URL)")
	maxDownload := f.Int64("max-download-mib", 2048, "maximum remote archive download size in MiB; 0 uses the 2048 MiB default")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("verify requires -f archive.zip")
	}
	n, err := archive.VerifyWithOptions(archive.VerifyOptions{Archive: *file, Format: *format, MaxDownloadBytes: *maxDownload * 1024 * 1024})
	if err == nil {
		fmt.Printf("Verified %d files\n", n)
	}
	return err
}

func extract(args []string) error {
	f := flag.NewFlagSet("extract", flag.ContinueOnError)
	file := f.String("f", "", "ZIP path (required)")
	format := f.String("format", "", "archive format (default inferred from path or URL)")
	dest := f.String("to", ".", "destination directory")
	overwrite := f.Bool("overwrite", false, "replace existing files")
	maxFiles := f.Int("max-files", 100000, "maximum file count; 0 disables")
	maxMiB := f.Int64("max-mib", 4096, "maximum total expanded size in MiB; 0 disables")
	maxDownload := f.Int64("max-download-mib", 2048, "maximum remote archive download size in MiB; 0 uses the 2048 MiB default")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("unzip requires -f archive")
	}
	maxBytes := *maxMiB * 1024 * 1024
	n, err := archive.Extract(archive.ExtractOptions{Archive: *file, Destination: *dest, Overwrite: *overwrite, MaxFiles: *maxFiles, MaxBytes: maxBytes, Format: *format, MaxDownloadBytes: *maxDownload * 1024 * 1024})
	if err == nil {
		fmt.Printf("Extracted %d files to %s\n", n, *dest)
	}
	return err
}

func split(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
func usage() {
	fmt.Print(`zipr - practical archive operations

Usage:
  zipr zip [-source DIR] [-o FILE] [options]
  zipr list -f FILE [options]
  zipr verify -f FILE [options]
  zipr unzip -f FILE -to DIR [options]
  zipr version
  zipr build

create and extract are accepted as aliases for zip and unzip.

zip uses built-in exclusions plus .zipignore. Run zip -dry-run to preview.
Supported formats include ZIP, TAR, TAR.GZ, GZIP, and 7z creation; RAR is read-only.
7z and RAR operations may require 7zz, 7z, or bsdtar on PATH.
`)
}
