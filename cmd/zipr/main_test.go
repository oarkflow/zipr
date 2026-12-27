package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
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

func TestVersionAndBuildCommands(t *testing.T) {
	var versionOutput bytes.Buffer
	if err := versionCommand(&versionOutput); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(versionOutput.String(), "zipr ") || strings.TrimSpace(versionOutput.String()) == "zipr " {
		t.Fatalf("version output = %q", versionOutput.String())
	}
	var buildOutput bytes.Buffer
	if err := buildCommand(&buildOutput); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"Version:", "Build:", "Go:", "Target:"} {
		if !strings.Contains(buildOutput.String(), field) {
			t.Fatalf("build output missing %q: %q", field, buildOutput.String())
		}
	}
}

func TestCreateDefaultsOutputNameAndSource(t *testing.T) {
	working := t.TempDir()
	if err := os.WriteFile(filepath.Join(working, "file.txt"), []byte("content"), 0644); err != nil {
		t.Fatal(err)
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(working); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(previous) }()

	if err := create(nil); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(working) + "-archive.zip"
	entries, err := archive.List(filepath.Join(working, name))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "file.txt" {
		t.Fatalf("archive entries = %+v, want file.txt", entries)
	}
}
