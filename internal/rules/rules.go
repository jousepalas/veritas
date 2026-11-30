// Package rules holds the versioned fiscal rules base. Built-in files are
// embedded; files placed in <data>/rules/fiscal/<cc>.md override them, so the
// yearly review can update rules without rebuilding.
package rules

import (
	"embed"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed fiscal/*.md
var fs embed.FS

var overrideDir string

// SetOverrideDir sets the folder with user-updated rules.
func SetOverrideDir(d string) { overrideDir = d }

// Get returns the rules text for a country code (lowercase file name).
func Get(cc string) (string, bool) {
	cc = strings.ToLower(cc)
	if overrideDir != "" {
		if b, err := os.ReadFile(filepath.Join(overrideDir, cc+".md")); err == nil {
			return string(b), true
		}
	}
	b, err := fs.ReadFile("fiscal/" + cc + ".md")
	if err != nil {
		return "", false
	}
	return string(b), true
}

// Save writes an override file.
func Save(cc, text string) error {
	if overrideDir == "" {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(overrideDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(overrideDir, strings.ToLower(cc)+".md"), []byte(text), 0o600)
}

// Countries lists the codes with a rules file.
func Countries() []string {
	set := map[string]bool{}
	entries, _ := fs.ReadDir("fiscal")
	for _, e := range entries {
		set[strings.TrimSuffix(e.Name(), ".md")] = true
	}
	if overrideDir != "" {
		es, _ := os.ReadDir(overrideDir)
		for _, e := range es {
			if strings.HasSuffix(e.Name(), ".md") {
				set[strings.TrimSuffix(e.Name(), ".md")] = true
			}
		}
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ForCountries concatenates general rules and the given countries.
func ForCountries(ccs []string) string {
	seen := map[string]bool{}
	var b strings.Builder
	if g, ok := Get("general"); ok {
		b.WriteString(g + "\n\n")
	}
	for _, cc := range ccs {
		cc = strings.ToLower(cc)
		if cc == "" || seen[cc] {
			continue
		}
		seen[cc] = true
		if t, ok := Get(cc); ok {
			b.WriteString(t + "\n\n")
		} else {
			b.WriteString("# " + strings.ToUpper(cc) + "\nNão detalhado na base de regras.\n\n")
		}
	}
	return b.String()
}

var revRe = regexp.MustCompile(`Última revisão:\s*(\d{4})`)

// ReviewYear returns the oldest review year among the given countries.
func ReviewYear(ccs []string) int {
	min := 0
	for _, cc := range append(ccs, "general") {
		t, ok := Get(cc)
		if !ok {
			continue
		}
		if m := revRe.FindStringSubmatch(t); m != nil {
			var y int
			for _, ch := range m[1] {
				y = y*10 + int(ch-'0')
			}
			if min == 0 || y < min {
				min = y
			}
		}
	}
	return min
}
