package archive

import (
	"archive/zip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeFormatsRoundTrip(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "hello.txt"), []byte("hello zipr"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "empty"), nil, 0644); err != nil {
		t.Fatal(err)
	}

	for _, format := range []string{FormatZIP, FormatTAR, FormatTARGZ} {
		t.Run(format, func(t *testing.T) {
			archivePath := filepath.Join(t.TempDir(), "sample."+format)
			if _, err := Create(Options{Root: root, Destination: archivePath, Format: format}); err != nil {
				t.Fatal(err)
			}
			entries, err := List(archivePath)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 2 {
				t.Fatalf("List returned %d entries, want 2", len(entries))
			}
			if n, err := Verify(archivePath); err != nil || n != 2 {
				t.Fatalf("Verify = (%d, %v), want (2, nil)", n, err)
			}
			dest := t.TempDir()
			if n, err := Extract(ExtractOptions{Archive: archivePath, Destination: dest}); err != nil || n != 2 {
				t.Fatalf("Extract = (%d, %v), want (2, nil)", n, err)
			}
			got, err := os.ReadFile(filepath.Join(dest, "nested", "hello.txt"))
			if err != nil || string(got) != "hello zipr" {
				t.Fatalf("extracted content = %q, err %v", got, err)
			}
			if info, err := os.Stat(filepath.Join(dest, "empty")); err != nil || info.Size() != 0 {
				t.Fatalf("empty file stat = (%v, %v)", info, err)
			}
		})
	}
}

func TestGZIPRoundTripAndHTTPInput(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(source, []byte("one gzip stream"), 0644); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(t.TempDir(), "notes.txt.gz")
	if _, err := Create(Options{Root: source, Destination: archivePath, Format: FormatGZIP}); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, http.FileServer(http.Dir(filepath.Dir(archivePath))))
	defer server.Close()
	url := server.URL + "/" + filepath.Base(archivePath)
	entries, err := ListWithOptions(ListOptions{Archive: url})
	if err != nil || len(entries) != 1 || entries[0].Size != int64(len("one gzip stream")) {
		t.Fatalf("remote List = (%+v, %v)", entries, err)
	}
	dest := t.TempDir()
	if n, err := Extract(ExtractOptions{Archive: url, Destination: dest}); err != nil || n != 1 {
		t.Fatalf("remote Extract = (%d, %v)", n, err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "notes.txt"))
	if err != nil || string(got) != "one gzip stream" {
		t.Fatalf("remote extracted content = %q, err %v", got, err)
	}
}

func TestExtractRejectsTraversal(t *testing.T) {
	archivePath := filepath.Join(t.TempDir(), "unsafe.zip")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("unsafe"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(ExtractOptions{Archive: archivePath, Destination: t.TempDir()}); err == nil {
		t.Fatal("Extract accepted a traversal path")
	}
}

func TestRemoteDownloadLimit(t *testing.T) {
	server := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer server.Close()
	if _, err := ListWithOptions(ListOptions{Archive: server.URL + "/archive.zip", MaxDownloadBytes: 4}); err == nil {
		t.Fatal("List accepted a remote archive over the download limit")
	}
}

func TestExtractEnforcesLimitsAndDoesNotFollowDestinationSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("content"), 0644); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(t.TempDir(), "limit.zip")
	if _, err := Create(Options{Root: root, Destination: archivePath}); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(ExtractOptions{Archive: archivePath, Destination: t.TempDir(), MaxFiles: 0, MaxBytes: 2}); err == nil {
		t.Fatal("Extract accepted an archive over the expanded-size limit")
	}

	dest := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dest, "nested")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "file.txt"), []byte("content"), 0644); err != nil {
		t.Fatal(err)
	}
	symlinkArchive := filepath.Join(t.TempDir(), "symlink.zip")
	if _, err := Create(Options{Root: root, Destination: symlinkArchive}); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(ExtractOptions{Archive: symlinkArchive, Destination: dest}); err == nil {
		t.Fatal("Extract followed a destination symlink")
	}
	if _, err := os.Stat(filepath.Join(outside, "file.txt")); !os.IsNotExist(err) {
		t.Fatalf("extraction wrote outside the destination: %v", err)
	}
}

func TestExternalBackendMissingTool(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := ListWithOptions(ListOptions{Archive: "anything.7z"}); err == nil || !strings.Contains(err.Error(), "requires 7zz, 7z, or bsdtar") {
		t.Fatalf("List error = %v, want missing-tool message", err)
	}
}

func newTestServer(t *testing.T, handler http.Handler) (server *httptest.Server) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Skipf("local HTTP listener unavailable in this environment: %v", r)
		}
	}()
	return httptest.NewServer(handler)
}
