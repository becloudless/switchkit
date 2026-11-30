package exporter

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The exporter must stay board-agnostic: it talks to the common API and lets
// the capabilities of the switch decide what is collected. Anything that
// depends on the board belongs in the board driver. See AGENTS.md at the root
// of the repository.

// boardIDs are the names that must not appear in exporter code. Keep in sync
// with the directories of boards/ (TestBoardListIsComplete checks it).
var boardIDs = []string{
	"css106p", "css318g", "css328p", "css354", "css610g", "css610pi",
	"sks3200", "zx-swtgw218as", "zxswtgw218as",
	"mikrotik", "swos", "routeros",
}

func sources(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, pattern := range []string{"*.go", "../../*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, files...)
	}
	if len(out) == 0 {
		t.Fatal("no exporter sources found")
	}
	return out
}

func TestExporterImportsNoBoard(t *testing.T) {
	for _, f := range sources(t) {
		file, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			if p := strings.Trim(imp.Path.Value, `"`); strings.Contains(p, "switchkit/boards") {
				t.Errorf("%s imports %s: use the common API only, put board behaviour in the driver of the board", f, p)
			}
		}
	}
}

func TestExporterNamesNoBoard(t *testing.T) {
	re := regexp.MustCompile(`(?i)(` + strings.Join(boardIDs, "|") + `)`)
	for _, f := range sources(t) {
		if filepath.Base(f) == "guard_test.go" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if m := re.FindString(line); m != "" {
				t.Errorf("%s:%d names %q: the exporter must not know boards, use the capabilities", f, i+1, m)
			}
		}
	}
}

func TestBoardListIsComplete(t *testing.T) {
	dirs, err := os.ReadDir("../../../boards")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if !d.IsDir() || d.Name() == "common" || d.Name() == "build" {
			continue
		}
		found := false
		for _, id := range boardIDs {
			if strings.ReplaceAll(id, "-", "") == strings.ReplaceAll(d.Name(), "-", "") || strings.HasPrefix(d.Name(), id) {
				found = true
			}
		}
		if !found {
			t.Errorf("board %s is missing from boardIDs in guard_test.go", d.Name())
		}
	}
}
