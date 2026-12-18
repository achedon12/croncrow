package journal

import (
	"regexp"
	"strconv"
	"strings"
)

// Kind of a classified log event.
type Kind int

// Event kinds.
const (
	KindNone          Kind = iota
	KindCronStart          // cron started a command
	KindCronEnd            // cronie CMDEND / Debian END (no exit status)
	KindRunPartsStart      // run-parts (cronie) starting a script
	KindRunPartsEnd        // run-parts (cronie) finished a script
	KindAnacronStart       // anacron job started
	KindAnacronEnd         // anacron job terminated
	KindUnitStart          // systemd is starting a unit
	KindUnitExit           // main process of a unit exited (with status)
	KindUnitSuccess        // unit finished successfully
	KindUnitFailed         // unit failed
	KindUnitOutput         // a line written by a unit
)

// Event is a classified log entry.
type Event struct {
	Kind    Kind
	Entry   Entry
	User    string
	Command string // cron command, or the script / job id for run-parts and anacron
	Dir     string // run-parts folder
	Unit    string
	Exit    *int
}

var (
	cronCmdRe     = regexp.MustCompile(`^\((\S+)\) (CMD|CMDEND|END) \((.*)\)\s*$`)
	busyboxCmdRe  = regexp.MustCompile(`^USER (\S+) pid +\d+ cmd (.*)$`)
	runPartsRe    = regexp.MustCompile(`^\((/[^)]+)\) (starting|finished) (\S+)`)
	anacronRe     = regexp.MustCompile("^Job `([^']+)' (started|terminated)(?:.*exit status: (\\d+))?")
	unitExitRe    = regexp.MustCompile(`^(\S+): Main process exited, code=(\w+), status=(\d+)`)
	unitFailedRe  = regexp.MustCompile(`^(\S+): Failed with result`)
	unitSuccessRe = regexp.MustCompile(`^(\S+): (?:Succeeded|Deactivated successfully)\.?$`)
)

func isCronIdent(id string) bool {
	switch id {
	case "CRON", "cron", "crond", "CROND", "/usr/sbin/cron", "/usr/sbin/crond":
		return true
	}
	return false
}

func isCronComm(comm string) bool {
	switch comm {
	case "cron", "crond", "CROND":
		return true
	}
	return false
}

// For journal entries, only the fields journald sets itself are believed:
// unit lifecycle messages must come from PID 1, cron lines from a root
// cron process, run-parts and anacron lines from root.
func trustedCron(e Entry) bool {
	return !e.Trusted || (e.UID == "0" && isCronComm(e.Comm))
}

func trustedRoot(e Entry) bool {
	return !e.Trusted || e.UID == "0"
}

func isSystemdIdent(e Entry) bool {
	if e.Trusted {
		return e.PID == "1" && e.Unit != ""
	}
	return e.Identifier == "systemd"
}

// Classify recognises the entries Croncrow cares about.
func Classify(e Entry) Event {
	ev := Event{Entry: e}
	msg := strings.TrimRight(e.Message, "\r\n")
	switch {
	case isCronIdent(e.Identifier) && trustedCron(e):
		if m := cronCmdRe.FindStringSubmatch(msg); m != nil {
			ev.User, ev.Command = m[1], m[3]
			if m[2] == "CMD" {
				ev.Kind = KindCronStart
			} else {
				ev.Kind = KindCronEnd
			}
		} else if m := busyboxCmdRe.FindStringSubmatch(msg); m != nil {
			ev.Kind, ev.User, ev.Command = KindCronStart, m[1], m[2]
		}
		return ev
	case e.Identifier == "run-parts" && trustedRoot(e):
		if m := runPartsRe.FindStringSubmatch(msg); m != nil {
			ev.Dir, ev.Command = m[1], m[3]
			if m[2] == "starting" {
				ev.Kind = KindRunPartsStart
			} else {
				ev.Kind = KindRunPartsEnd
			}
		}
		return ev
	case e.Identifier == "anacron" && trustedRoot(e):
		if m := anacronRe.FindStringSubmatch(msg); m != nil {
			ev.Command = m[1]
			if m[2] == "started" {
				ev.Kind = KindAnacronStart
			} else {
				ev.Kind = KindAnacronEnd
				code := 0
				if m[3] != "" {
					code, _ = strconv.Atoi(m[3])
				}
				ev.Exit = &code
			}
		}
		return ev
	case isSystemdIdent(e):
		return classifyUnit(ev, msg)
	case e.Trusted && e.SystemdUnit != "" && e.PID != "1":
		ev.Kind = KindUnitOutput
		ev.Unit = e.SystemdUnit
		return ev
	}
	return ev
}

func classifyUnit(ev Event, msg string) Event {
	e := ev.Entry
	ev.Unit = e.Unit
	switch e.MessageID {
	case msgUnitStarting:
		ev.Kind = KindUnitStart
		return ev
	case msgUnitProcessExit:
		ev.Kind = KindUnitExit
		if e.ExitCode == "exited" {
			if n, err := strconv.Atoi(e.ExitStatus); err == nil {
				ev.Exit = &n
			}
		}
		if ev.Exit == nil {
			n := 1 // killed or dumped
			ev.Exit = &n
		}
		return ev
	case msgUnitSuccess:
		ev.Kind = KindUnitSuccess
		return ev
	case msgUnitFailed:
		ev.Kind = KindUnitFailed
		return ev
	case msgUnitStarted:
		if e.JobResult != "" && e.JobResult != "done" {
			ev.Kind = KindUnitFailed
			return ev
		}
		// "Finished x.service" for oneshot units also means success.
		if strings.HasPrefix(msg, "Finished ") {
			ev.Kind = KindUnitSuccess
		}
		return ev
	case msgUnitResult:
		if e.JobResult != "" && e.JobResult != "done" {
			ev.Kind = KindUnitFailed
		}
		return ev
	}
	// Text fallbacks for journals without catalog ids.
	switch {
	case strings.HasPrefix(msg, "Starting "):
		ev.Kind = KindUnitStart
	case unitExitRe.MatchString(msg):
		m := unitExitRe.FindStringSubmatch(msg)
		if ev.Unit == "" {
			ev.Unit = m[1]
		}
		ev.Kind = KindUnitExit
		n, _ := strconv.Atoi(m[3])
		if m[2] != "exited" {
			n = 1
		}
		ev.Exit = &n
	case unitSuccessRe.MatchString(msg):
		if ev.Unit == "" {
			ev.Unit = unitSuccessRe.FindStringSubmatch(msg)[1]
		}
		ev.Kind = KindUnitSuccess
	case unitFailedRe.MatchString(msg), strings.HasPrefix(msg, "Failed to start "):
		if m := unitFailedRe.FindStringSubmatch(msg); m != nil && ev.Unit == "" {
			ev.Unit = m[1]
		}
		ev.Kind = KindUnitFailed
	case strings.HasPrefix(msg, "Finished "):
		ev.Kind = KindUnitSuccess
	}
	if ev.Unit == "" {
		ev.Kind = KindNone
	}
	return ev
}
