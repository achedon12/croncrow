package sshpoll

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCommandsAreFixed pins the commands run on SSH hosts: changing one
// must change this test and docs/ssh.md.
func TestCommandsAreFixed(t *testing.T) {
	if len(Commands) != 10 {
		t.Fatalf("%d commands, want 10", len(Commands))
	}
	seen := map[string]bool{}
	for _, c := range Commands {
		if seen[c] {
			t.Errorf("%q listed twice", c)
		}
		seen[c] = true
		for _, r := range c {
			if r < ' ' || r > '~' {
				t.Errorf("%q: only printable ASCII", c)
				break
			}
		}
		if script, ok := strings.CutPrefix(c, "sh -c '"); ok {
			if !strings.HasSuffix(script, "'") || strings.Contains(strings.TrimSuffix(script, "'"), "'") {
				t.Errorf("%q: a script must be one single-quoted word", c)
			}
		}
	}
	for _, want := range []string{"crontab -l", "systemctl list-timers --all --no-pager --output=json"} {
		if !seen[want] {
			t.Errorf("%q missing", want)
		}
	}
	doc, err := os.ReadFile("../../docs/ssh.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range Commands {
		if !strings.Contains(string(doc), c) {
			t.Errorf("docs/ssh.md does not show %q", c)
		}
	}
}

// TestOnlyConstantCommands reads the package's code: every command given
// to Run or to a Runner is one of the Cmd constants (or the local cmd,
// itself only ever set to one), never a string built at run time.
func TestOnlyConstantCommands(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	isCmd := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && (strings.HasPrefix(id.Name, "Cmd") || id.Name == "cmd")
	}
	calls := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				fn, ok := n.Fun.(*ast.Ident)
				if !ok || (fn.Name != "Run" && fn.Name != "run") {
					return true
				}
				calls++
				if arg := n.Args[len(n.Args)-1]; !isCmd(arg) {
					t.Errorf("%s: command %s is not a constant", fset.Position(n.Pos()), types(arg))
				}
			case *ast.AssignStmt:
				for i, lhs := range n.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == "cmd" && i < len(n.Rhs) {
						if rhs, ok := n.Rhs[i].(*ast.Ident); !ok || !strings.HasPrefix(rhs.Name, "Cmd") {
							t.Errorf("%s: cmd set to something else than a constant", fset.Position(n.Pos()))
						}
					}
				}
			}
			return true
		})
	}
	if calls < 8 {
		t.Fatalf("only %d command calls found: the check no longer sees them", calls)
	}
}

func types(e ast.Expr) string {
	switch e.(type) {
	case *ast.BasicLit:
		return "(a literal)"
	case *ast.BinaryExpr:
		return "(a concatenation)"
	case *ast.CallExpr:
		return "(a call)"
	}
	return "(an expression)"
}

func TestValidUnitName(t *testing.T) {
	for _, ok := range []string{"backup.timer", "backup.service", "getty@tty1.service", "a-b_c:d.timer", "systemd-tmpfiles-clean.timer"} {
		if !ValidUnitName(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", ".timer", "x.socket", "a b.timer", "a;rm -rf.timer", "$(id).service", "a'b.timer", "a\nb.timer",
		"foo\\x2dbar.service", strings.Repeat("a", 201) + ".timer", "backup.timer.bak"} {
		if ValidUnitName(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
