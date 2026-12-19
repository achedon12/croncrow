package hygiene

import (
	"path"
	"slices"
	"strconv"
	"strings"
)

// A small reading of the shell syntax of a cron command: enough to find
// its simple commands, their words (unquoted) and their redirections. It
// never runs anything and never fails: what it does not understand ends
// up as words.

// redirect is a redirection of a simple command.
type redirect struct {
	// fd is the descriptor redirected; bothFDs for &> (bash).
	fd int
	// op: ">", ">>", ">&" (to a descriptor), "<".
	op     string
	target string
	// start and end: where it is written in the command, in bytes.
	start, end int
}

const bothFDs = -1

// simple is a simple command: its words and redirections, in order.
type simple struct {
	words     []string
	redirects []redirect
}

// parseCommand splits a command at ; & && | || ( ) and new lines into
// simple commands. Quotes and backslashes are read like sh does;
// $(…) and `…` stay inside the word that holds them.
func parseCommand(cmd string) []simple {
	var out []simple
	var cur simple
	var word strings.Builder
	inWord, quoted, wordStart := false, false, 0
	flushWord := func() {
		if inWord {
			cur.words = append(cur.words, word.String())
		}
		word.Reset()
		inWord, quoted = false, false
	}
	flush := func() {
		flushWord()
		if len(cur.words) > 0 || len(cur.redirects) > 0 {
			out = append(out, cur)
		}
		cur = simple{}
	}
	startWord := func(i int) {
		if !inWord {
			inWord, wordStart = true, i
		}
	}
	for i := 0; i < len(cmd); {
		c := cmd[i]
		switch {
		case c == '\\':
			startWord(i)
			if i+1 < len(cmd) {
				word.WriteByte(cmd[i+1])
			}
			i += 2
		case c == '\'' || c == '"' || c == '`' || (c == '$' && i+1 < len(cmd) && cmd[i+1] == '('):
			startWord(i)
			s, n := readQuoted(cmd, i)
			word.WriteString(s)
			quoted = quoted || c == '\'' || c == '"'
			i = n
		case c == ' ' || c == '\t':
			flushWord()
			i++
		case c == ';' || c == '|' || c == '(' || c == ')' || c == '\n':
			flush()
			i++
		case c == '&' && i+1 < len(cmd) && cmd[i+1] == '>':
			flushWord()
			op, n := ">", i+2
			if n < len(cmd) && cmd[n] == '>' {
				op, n = ">>", n+1
			}
			target, end := readTarget(cmd, n)
			cur.redirects = append(cur.redirects, redirect{fd: bothFDs, op: op, target: target, start: i, end: end})
			i = end
		case c == '&':
			flush()
			i++
			if i < len(cmd) && cmd[i] == '&' {
				i++
			}
		case c == '>' || c == '<':
			fd, start := 1, i
			if c == '<' {
				fd = 0
			}
			if w := word.String(); inWord && !quoted && w != "" && allDigits(w) {
				fd, _ = strconv.Atoi(w)
				start = wordStart
				word.Reset()
				inWord = false
			} else {
				flushWord()
			}
			op, n := string(c), i+1
			if n < len(cmd) {
				switch {
				case c == '>' && cmd[n] == '>':
					op, n = ">>", n+1
				case cmd[n] == '&':
					op, n = string(c)+"&", n+1
				case c == '>' && cmd[n] == '|':
					n++
				case c == '<' && cmd[n] == '<':
					op, n = "<<", n+1
				}
			}
			target, end := readTarget(cmd, n)
			cur.redirects = append(cur.redirects, redirect{fd: fd, op: op, target: target, start: start, end: end})
			i = end
		default:
			startWord(i)
			word.WriteByte(c)
			i++
		}
	}
	flush()
	return out
}

// readQuoted reads the quoted part starting at i ('…', "…", `…` or
// $(…)) and returns its text (without the quotes for '…' and "…", as
// written for the others) and where it ends.
func readQuoted(cmd string, i int) (string, int) {
	var b strings.Builder
	switch cmd[i] {
	case '\'':
		end := strings.IndexByte(cmd[i+1:], '\'')
		if end < 0 {
			return cmd[i+1:], len(cmd)
		}
		return cmd[i+1 : i+1+end], i + 2 + end
	case '"':
		j := i + 1
		for j < len(cmd) && cmd[j] != '"' {
			if cmd[j] == '\\' && j+1 < len(cmd) && strings.IndexByte("\"\\$`", cmd[j+1]) >= 0 {
				j++
			}
			b.WriteByte(cmd[j])
			j++
		}
		return b.String(), min(j+1, len(cmd))
	case '`':
		end := strings.IndexByte(cmd[i+1:], '`')
		if end < 0 {
			return cmd[i:], len(cmd)
		}
		return cmd[i : i+2+end], i + 2 + end
	}
	// $( … ), nested parentheses counted.
	depth, j := 0, i+1
	for ; j < len(cmd); j++ {
		switch cmd[j] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 {
			return cmd[i : j+1], j + 1
		}
	}
	return cmd[i:], len(cmd)
}

// readTarget reads the word a redirection points to, after its blanks.
func readTarget(cmd string, i int) (string, int) {
	for i < len(cmd) && (cmd[i] == ' ' || cmd[i] == '\t') {
		i++
	}
	var b strings.Builder
	for i < len(cmd) {
		c := cmd[i]
		switch {
		case c == '\\' && i+1 < len(cmd):
			b.WriteByte(cmd[i+1])
			i += 2
		case c == '\'' || c == '"' || c == '`' || (c == '$' && i+1 < len(cmd) && cmd[i+1] == '('):
			s, n := readQuoted(cmd, i)
			b.WriteString(s)
			i = n
		case strings.IndexByte(" \t;&|()<>\n", c) >= 0:
			return b.String(), i
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), i
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// keywords are the shell words that come before a command.
var keywords = map[string]bool{
	"if": true, "then": true, "else": true, "elif": true, "do": true, "while": true, "until": true,
	"!": true, "{": true, "time": true, "exec": true,
}

// wrappers run the command that follows them: how many words they take
// before it besides their options, and their options that take a value.
var wrappers = map[string]struct {
	args   int
	values string
}{
	"sudo": {0, "-u -g -C -h -p"}, "nice": {0, "-n"}, "ionice": {0, "-c -n -p"}, "nohup": {}, "timeout": {1, "-s -k"},
	"flock": {1, "-w -E"}, "env": {}, "chronic": {}, "setsid": {}, "stdbuf": {0, "-i -o -e"}, "run-one": {},
	"lckdo": {1, "-W"}, "setlock": {1, ""},
}

// programs returns the programs a simple command runs: its first word
// (past variable assignments and keywords) and, for a wrapper (sudo,
// nice, timeout…), the program it runs too.
func (s simple) programs() []string {
	var out []string
	w := s.words
	for len(w) > 0 {
		for len(w) > 0 && (keywords[w[0]] || isAssignment(w[0])) {
			w = w[1:]
		}
		if len(w) == 0 {
			break
		}
		out = append(out, w[0])
		wr, ok := wrappers[path.Base(w[0])]
		if !ok {
			break
		}
		values := strings.Fields(wr.values)
		w = w[1:]
		for len(w) > 0 && strings.HasPrefix(w[0], "-") {
			if slices.Contains(values, w[0]) && len(w) > 1 {
				w = w[1:]
			}
			w = w[1:]
		}
		for skip := wr.args; skip > 0 && len(w) > 0; skip-- {
			w = w[1:]
		}
	}
	return out
}

// isAssignment reports whether a word sets a variable (NAME=value).
func isAssignment(w string) bool {
	name, _, ok := strings.Cut(w, "=")
	if !ok || name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// stderrDiscarded reports whether the redirections of a simple command
// leave its error output nowhere (/dev/null, or closed), and the
// redirections to /dev/null involved.
func (s simple) stderrDiscarded() (bool, []redirect) {
	dest := map[int]string{1: "&1", 2: "&2"}
	var null []redirect
	for _, r := range s.redirects {
		switch {
		case r.op == ">&" && allDigits(r.target):
			n, _ := strconv.Atoi(r.target)
			if d, ok := dest[n]; ok {
				dest[r.fd] = d
			} else {
				dest[r.fd] = "&" + r.target
			}
		case r.op == ">&" && r.target == "-":
			dest[r.fd] = "/dev/null"
		case r.op == ">&" && r.fd == 1, r.fd == bothFDs:
			// ">& file" and "&> file": both outputs.
			dest[1], dest[2] = r.target, r.target
		case r.op == ">" || r.op == ">>":
			dest[r.fd] = r.target
		default:
			continue
		}
		if r.target == "/dev/null" {
			null = append(null, r)
		}
	}
	return dest[2] == "/dev/null", null
}

// IsEnvName reports whether name is a valid variable name.
func IsEnvName(name string) bool { return isAssignment(name + "=") }
