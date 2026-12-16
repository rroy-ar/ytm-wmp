// Command designlint checks the design decisions recorded in AGENTS.md,
// docs/adr/ and docs/plan/ that go vet knows nothing about: package layering,
// Draw() purity, single ownership of playback state, audio teardown order,
// bounded reads, atomic writes, and so on.
//
// Usage, from the module root:
//
//	go run ./tools/designlint [packages]
//
// It exits with 1 when a rule is broken and 2 when the code cannot be loaded.
// There is no suppression comment on purpose: an exception is a design change,
// so it goes in the tables of rules.go together with the document they cite.
package main

import (
	"cmp"
	"flag"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"slices"
)

func main() {
	list := flag.Bool("rules", false, "list the rules and the documents they come from, then exit")
	flag.Parse()

	if *list {
		for _, r := range allRules {
			fmt.Printf("%-18s %s\n%-18s   %s\n", r.name, r.summary, "", r.doc)
		}
		return
	}

	patterns := flag.Args()
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	findings, err := run(".", patterns)
	if err != nil {
		fmt.Fprintln(os.Stderr, "designlint:", err)
		os.Exit(2)
	}
	for _, f := range findings {
		fmt.Println(f)
	}
	if len(findings) > 0 {
		fmt.Fprintf(os.Stderr, "designlint: %d broken design rule(s)\n", len(findings))
		os.Exit(1)
	}
}

type finding struct {
	pos  token.Position
	rule *rule
	msg  string
}

func (f finding) String() string {
	return fmt.Sprintf("%s: %s: %s [%s]", f.pos, f.rule.name, f.msg, f.rule.doc)
}

// run loads the packages matching patterns in dir and applies every rule.
func run(dir string, patterns []string) ([]finding, error) {
	prog, err := load(dir, patterns)
	if err != nil {
		return nil, err
	}
	return checkProgram(prog), nil
}

// checkProgram applies every rule to an already loaded program.
func checkProgram(prog *program) []finding {
	var out []finding
	seen := make(map[string]bool)
	for _, r := range allRules {
		r.check(prog, func(pos token.Pos, format string, args ...any) {
			f := finding{pos: prog.fset.Position(pos), rule: r, msg: fmt.Sprintf(format, args...)}
			if rel, err := filepath.Rel(prog.root, f.pos.Filename); err == nil {
				f.pos.Filename = rel
			}
			// One line can be reached through several paths; report it once.
			key := fmt.Sprint(f.pos, r.name)
			if !seen[key] {
				seen[key] = true
				out = append(out, f)
			}
		})
	}
	slices.SortFunc(out, func(a, b finding) int {
		return cmp.Or(
			cmp.Compare(a.pos.Filename, b.pos.Filename),
			cmp.Compare(a.pos.Line, b.pos.Line),
			cmp.Compare(a.pos.Column, b.pos.Column),
			cmp.Compare(a.rule.name, b.rule.name),
		)
	})
	return out
}
