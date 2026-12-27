package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oarkflow/zipr/archive"
)

func TestCreateUsesIgnoreFileFromWorkingDirectory(t *testing.T) {
	working := t.TempDir()
	source := filepath.Join(working, "source")
	if err := os.MkdirAll(source, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(working, ".zipignore"), []byte("skip.txt\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"skip.txt": "skip", "keep.txt": "keep"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(working); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(previous) }()

	output := filepath.Join(working, "out.zip")
	if err := create([]string{"-source", source, "-o", output}); err != nil {
		t.Fatal(err)
	}
	entries, err := archive.List(output)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "keep.txt" {
		t.Fatalf("archive entries = %+v, want only keep.txt", entries)
	}
}
