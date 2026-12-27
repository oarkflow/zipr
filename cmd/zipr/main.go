package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/oarkflow/zipr/archive"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "create":
		err = create(os.Args[2:])
	case "list":
		err = list(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	case "extract":
		err = extract(os.Args[2:])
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

func create(args []string) error {
	f := flag.NewFlagSet("create", flag.ContinueOnError)
	root := f.String("source", ".", "source directory")
	out := f.String("o", "", "output ZIP path (required)")
	ignore := f.String("ignore", ".zipignore", "ignore file")
	exclude := f.String("exclude", "", "extra comma-separated ignore patterns")
	include := f.String("include", "", "only include comma-separated file or folder globs")
	compression := f.String("compression", "deflate", "deflate or store")
	level := f.Int("level", 0, "deflate level 1-9; 0 uses default")
	dry := f.Bool("dry-run", false, "show the planned files without writing")
	manifest := f.Bool("manifest", false, "embed ZIPR-MANIFEST.json")
	checksum := f.Bool("sha256", false, "write a .sha256 sidecar file")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		return fmt.Errorf("create requires -o archive.zip")
	}
	r, err := archive.Create(archive.Options{Root: *root, Destination: *out, IgnoreFile: *ignore, Exclude: split(*exclude), Include: split(*include), Compression: *compression, Level: *level, DryRun: *dry, Manifest: *manifest, Checksum: *checksum})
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

func list(args []string) error {
	f := flag.NewFlagSet("list", flag.ContinueOnError)
	file := f.String("f", "", "ZIP path (required)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("list requires -f archive.zip")
	}
	entries, err := archive.List(*file)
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
	if err := f.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("verify requires -f archive.zip")
	}
	n, err := archive.Verify(*file)
	if err == nil {
		fmt.Printf("Verified %d files\n", n)
	}
	return err
}

func extract(args []string) error {
	f := flag.NewFlagSet("extract", flag.ContinueOnError)
	file := f.String("f", "", "ZIP path (required)")
	dest := f.String("to", ".", "destination directory")
	overwrite := f.Bool("overwrite", false, "replace existing files")
	maxFiles := f.Int("max-files", 100000, "maximum file count; 0 disables")
	maxMiB := f.Int64("max-mib", 4096, "maximum total expanded size in MiB; 0 disables")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("extract requires -f archive.zip")
	}
	maxBytes := *maxMiB * 1024 * 1024
	n, err := archive.Extract(archive.ExtractOptions{Archive: *file, Destination: *dest, Overwrite: *overwrite, MaxFiles: *maxFiles, MaxBytes: maxBytes})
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
	fmt.Print(`zipr - practical ZIP archive operations

Usage:
  zipr create -source DIR -o FILE.zip [options]
  zipr list -f FILE.zip
  zipr verify -f FILE.zip
  zipr extract -f FILE.zip -to DIR [options]

Create uses built-in exclusions plus .zipignore. Run create -dry-run to preview.
`)
}
