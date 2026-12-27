package archive

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"strings"
)

var defaultIgnore = []string{
	".git/", ".hg/", ".svn/", ".idea/", ".vscode/", ".DS_Store", "Thumbs.db",
	"node_modules/", "vendor/", "bin/", "obj/", "target/", "dist/", "build/", "coverage/",
	".next/", ".nuxt/", ".output/", ".angular/", ".svelte-kit/", ".turbo/", ".cache/",
	"__pycache__/", ".pytest_cache/", ".mypy_cache/", ".ruff_cache/", ".tox/", ".venv/", "venv/",
	".terraform/", "Pods/", "Carthage/", "DerivedData/",
	"*.log", "logs/", "*.db", "*.db-*", "*.sqlite", "*.sqlite3", "*.zip", "*.7z", "*.rar", "*.tar", "*.gz", "*.tgz", "*.bz2", "*.xz",
	"*.exe", "*.dll", "*.so", "*.dylib", "*.test", "*.out", "*.vsix", "*.pyc", "*.pyo",
	".env", ".env.*", "!.env.example", "!.env.*.example", "*.pem", "*.key", "*.p12", "*.pfx",
}

type rule struct {
	pattern  string
	negate   bool
	anchored bool
	slash    bool
}

func loadRules(file string, extra []string) ([]rule, error) {
	lines := append([]string(nil), defaultIgnore...)
	if file != "" {
		f, err := os.Open(file)
		if err == nil {
			s := bufio.NewScanner(f)
			for s.Scan() {
				lines = append(lines, s.Text())
			}
			readErr, closeErr := s.Err(), f.Close()
			if readErr != nil {
				return nil, fmt.Errorf("read ignore file: %w", readErr)
			}
			if closeErr != nil {
				return nil, fmt.Errorf("close ignore file: %w", closeErr)
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("open ignore file: %w", err)
		}
	}
	lines = append(lines, extra...)
	var rules []rule
	for index, raw := range lines {
		v := strings.TrimRight(raw, " \t\r")
		if v == "" || strings.HasPrefix(v, "#") {
			continue
		}
		if strings.HasPrefix(v, `\#`) || strings.HasPrefix(v, `\!`) {
			v = v[1:]
		}
		r := rule{}
		if strings.HasPrefix(v, "!") {
			r.negate, v = true, strings.TrimPrefix(v, "!")
		}
		if strings.HasPrefix(v, "/") {
			r.anchored, v = true, strings.TrimPrefix(v, "/")
		}
		v = strings.TrimSuffix(v, "/")
		if v == "" {
			return nil, fmt.Errorf("ignore pattern %d is empty", index+1)
		}
		if _, err := path.Match(v, "probe"); err != nil {
			return nil, fmt.Errorf("invalid ignore pattern %q: %w", v, err)
		}
		r.pattern, r.slash = v, strings.Contains(v, "/")
		rules = append(rules, r)
	}
	return rules, nil
}

func ignored(name string, rules []rule) bool {
	result := false
	for _, r := range rules {
		if ruleMatches(r, name) {
			result = !r.negate
		}
	}
	return result
}

func ruleMatches(r rule, name string) bool {
	parts := strings.Split(path.Clean(name), "/")
	if r.anchored && !r.slash {
		ok, _ := path.Match(r.pattern, parts[0])
		return ok
	}
	if !r.slash {
		for _, part := range parts {
			if ok, _ := path.Match(r.pattern, part); ok {
				return true
			}
		}
		return false
	}
	for end := 1; end <= len(parts); end++ {
		if matchPath(r.pattern, strings.Join(parts[:end], "/")) {
			return true
		}
	}
	return false
}

func matchPath(pattern, name string) bool {
	patterns, names := strings.Split(pattern, "/"), strings.Split(name, "/")
	var match func(int, int) bool
	match = func(pi, ni int) bool {
		if pi == len(patterns) {
			return ni == len(names)
		}
		if patterns[pi] == "**" {
			if match(pi+1, ni) {
				return true
			}
			return ni < len(names) && match(pi, ni+1)
		}
		if ni == len(names) {
			return false
		}
		ok, err := path.Match(patterns[pi], names[ni])
		return err == nil && ok && match(pi+1, ni+1)
	}
	return match(0, 0)
}
