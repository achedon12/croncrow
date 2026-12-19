package store

import (
	"path"
	"strings"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/redact"
)

// skipWords are shell words that do not name what a command does.
var skipWords = map[string]bool{
	"cd": true, "test": true, "[": true, "[[": true, "if": true, "then": true, "env": true, "nice": true, "ionice": true,
	"flock": true, "timeout": true, "sudo": true, "su": true, "exec": true, "command": true, "chronic": true, "true": true,
	"!": true, "{": true, "}": true, "(": true, ")": true, "sleep": true, "export": true,
}

// runners are programs whose first argument says more than their name.
var runners = map[string]bool{
	"sh": true, "bash": true, "php": true, "python": true, "python3": true, "node": true, "perl": true, "ruby": true,
	"run-parts": true, "docker": true, "systemctl": true, "java": true,
}

func isOperator(w string) bool {
	switch w {
	case "&&", "||", ";", "|", "&":
		return true
	}
	return false
}

func base(w string) string {
	w = strings.Trim(w, `"';`)
	b := path.Base(w)
	for _, ext := range []string{".sh", ".py", ".pl", ".rb", ".php", ".js"} {
		if strings.HasSuffix(b, ext) && len(b) > len(ext) {
			return strings.TrimSuffix(b, ext)
		}
	}
	return b
}

// CommandLabel returns a short human name for a shell command, e.g.
// "/usr/local/bin/vacuum.sh --all" -> "vacuum",
// "cd / && run-parts --report /etc/cron.hourly" -> "run-parts cron.hourly".
func CommandLabel(cmd string) string {
	cmd = redact.Command(cmd)
	words := strings.Fields(cmd)
	for i := 0; i < len(words); i++ {
		w := words[i]
		switch {
		case w == "[" || w == "[[":
			for i+1 < len(words) && !strings.HasPrefix(words[i+1], "]") {
				i++
			}
			i++
			continue
		case w == "test":
			for i+1 < len(words) && !isOperator(words[i+1]) {
				i++
			}
			continue
		case w == "cd" || w == "flock" || w == "timeout" || w == "sleep":
			for i+1 < len(words) && strings.HasPrefix(words[i+1], "-") {
				i++ // options
			}
			i++ // the argument (directory, lock file, duration)
			continue
		case skipWords[w], isOperator(w), strings.HasPrefix(w, "-"), strings.HasPrefix(w, ">"), strings.HasPrefix(w, "2>"):
			continue
		case strings.Contains(w, "=") && !strings.HasPrefix(w, "/"):
			continue // VAR=value
		}
		b := base(w)
		if b == "" || b == "/" || b == "." {
			continue
		}
		if runners[b] {
			for _, arg := range words[i+1:] {
				if isOperator(arg) {
					break
				}
				if strings.HasPrefix(arg, "-") {
					continue
				}
				if a := base(arg); a != "" && a != "/" {
					return b + " " + a
				}
			}
		}
		return b
	}
	if len(cmd) > 40 {
		return cmd[:40] + "…"
	}
	return cmd
}

// Label returns a short human name for a job.
func (j *Job) Label() string {
	switch j.Type {
	case protocol.JobTimer:
		if j.Unit != "" {
			return strings.TrimSuffix(j.Unit, ".timer")
		}
	case protocol.JobRunParts:
		return path.Base(j.Command)
	case protocol.JobAnacron:
		if j.Description != "" {
			return j.Description
		}
	case JobPush, JobGitHub, JobGitLab, JobGitea:
		return j.Description
	case protocol.JobK8sCronJob, protocol.JobOfelia, protocol.JobSchTask, protocol.JobLaunchd, protocol.JobNomad:
		// The CronJob's name, the Ofelia job's name, the task's name, the
		// launchd job's label, the Nomad job's name.
		if j.Description != "" {
			return j.Description
		}
	}
	return CommandLabel(j.Command)
}

// LabelFor builds a label from bare job fields (used by joined listings).
func LabelFor(typ, command, unit, description string) string {
	j := Job{Type: typ, Command: command, Unit: unit, Description: description}
	return j.Label()
}
