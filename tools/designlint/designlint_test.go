package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRulesOnBrokenModule compares the findings in testdata/broken with its
// "// want rule" comments, so that a rule can neither stop firing nor start to
// flag the correct code next to each mistake.
func TestRulesOnBrokenModule(t *testing.T) {
	dir := filepath.Join("testdata", "broken")
	want := make(map[string]bool)
	covered := make(map[string]bool)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".go" {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			_, rules, _ := strings.Cut(line, "// want ")
			for _, r := range strings.Fields(rules) {
				want[fmt.Sprintf("%s:%d %s", filepath.ToSlash(rel), i+1, r)] = true
				covered[r] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	findings, err := run(dir, []string{"./..."})
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]bool)
	for _, f := range findings {
		key := fmt.Sprintf("%s:%d %s", filepath.ToSlash(f.pos.Filename), f.pos.Line, f.rule.name)
		got[key] = true
		if !want[key] {
			t.Errorf("unexpected finding: %s", f)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(want)) {
		if !got[key] {
			t.Errorf("rule did not fire: %s", key)
		}
	}
	for _, r := range allRules {
		if !covered[r.name] {
			t.Errorf("testdata/broken has no case for rule %s", r.name)
		}
	}
}

// TestRepositoryFollowsDesign also keeps the tables honest: a rule that looks
// up a renamed type or package would otherwise pass without checking anything.
func TestRepositoryFollowsDesign(t *testing.T) {
	root := filepath.Join("..", "..")
	prog, err := load(root, []string{"./..."})
	if err != nil {
		t.Fatal(err)
	}
	for path := range layers {
		if prog.lookup(path) == nil {
			t.Errorf("layers names %s, which does not exist", path)
		}
	}
	for _, users := range thirdParty {
		for _, path := range users {
			if prog.lookup(path) == nil {
				t.Errorf("thirdParty names %s, which does not exist", path)
			}
		}
	}
	for _, file := range subprocessFiles {
		if _, err := os.Stat(filepath.Join(root, file)); err != nil {
			t.Errorf("subprocessFiles: %v", err)
		}
	}
	for path, names := range map[string][]string{
		"internal/playback": {"Snapshot", "Sink", "actor", "queue", "gaplessState", "taskSlot"},
		"internal/audio":    {"Source"},
		"internal/ui":       {"AudioLifecycle", "Game"},
		"internal/model":    {"StreamInfo"},
	} {
		for _, name := range names {
			if prog.lookup(path).types.Scope().Lookup(name) == nil {
				t.Errorf("the rules look for %s.%s, which does not exist", path, name)
			}
		}
	}
	if prog.funcs["(*"+prog.module+"/internal/ui.Game).Draw"] == nil {
		t.Error("the draw-pure rule looks for (*ui.Game).Draw, which does not exist")
	}

	for _, r := range allRules {
		for _, word := range strings.Fields(r.doc) {
			if word = strings.TrimRight(word, ";,"); strings.HasSuffix(word, ".md") {
				if _, err := os.Stat(filepath.Join(root, word)); err != nil {
					t.Errorf("rule %s cites a missing document: %v", r.name, err)
				}
			}
		}
	}

	findings, err := run(root, []string{"./..."})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		t.Error(f)
	}
}
