package archive

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAnchoredDirectoryRulesStayAtRoot(t *testing.T) {
	rules, err := loadRules("", []string{"/data/", "/cmd/xql/data/"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		want bool
	}{
		{"data/file.bin", true},
		{"cmd/xql/data/file.bin", true},
		{"nested/data/file.bin", false},
		{"cmd/other/data/file.bin", false},
		{"cmd/xql/data-copy/file.bin", false},
	}
	for _, tc := range cases {
		if got := ignored(tc.name, rules); got != tc.want {
			t.Errorf("ignored(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestIgnoreNegationsAndWildcardPatterns(t *testing.T) {
	rules, err := loadRules("", []string{
		"*.tsx",
		"!/src/pages/DataPage.tsx",
		"**/generated/**",
		"!src/generated/Keep.tsx",
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		want bool
	}{
		{"DataPage.tsx", true},
		{"src/components/DataPage.tsx", true},
		{"src/pages/DataPage.tsx", false},
		{"src/generated/Drop.tsx", true},
		{"src/generated/Keep.tsx", false},
	}
	for _, tc := range cases {
		if got := ignored(tc.name, rules); got != tc.want {
			t.Errorf("ignored(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEnvironmentExampleNegations(t *testing.T) {
	rules, err := loadRules("", nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		want bool
	}{
		{".env", true},
		{".env.local", true},
		{".env.example", false},
		{".env.local.example", false},
		{"config/.env.production", true},
	}
	for _, tc := range cases {
		if got := ignored(tc.name, rules); got != tc.want {
			t.Errorf("ignored(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPlanHonorsScopedIgnoreFileRules(t *testing.T) {
	root := t.TempDir()
	files := []string{
		"DataPage.tsx",
		"xql/DataPage.tsx",
		"data/private.json",
		"cmd/xql/data/private.json",
		"packages/ui/data/fixture.json",
		".env",
		".env.local",
		".env.example",
		".env.local.example",
	}
	for _, name := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	ignore := filepath.Join(root, ".zipignore")
	rules := "/data/\n/cmd/xql/data/\n.env\n.env.*\n!.env.example\n!.env.*.example\n"
	if err := os.WriteFile(ignore, []byte(rules), 0644); err != nil {
		t.Fatal(err)
	}
	entries, err := Plan(Options{Root: root, IgnoreFile: ignore})
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]bool, len(entries))
	for _, entry := range entries {
		got[entry.Name] = true
	}
	for _, name := range []string{"DataPage.tsx", "xql/DataPage.tsx", "packages/ui/data/fixture.json", ".env.example", ".env.local.example"} {
		if !got[name] {
			t.Errorf("Plan omitted allowed path %q", name)
		}
	}
	for _, name := range []string{"data/private.json", "cmd/xql/data/private.json", ".env", ".env.local"} {
		if got[name] {
			t.Errorf("Plan included ignored path %q", name)
		}
	}
}
