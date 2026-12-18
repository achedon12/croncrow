// Package schtasks reads the Windows Task Scheduler for croncrow-agent:
// the tasks, from the XML of `schtasks /query /xml ONE`, become jobs, and
// the task history, from the Microsoft-Windows-TaskScheduler/Operational
// event log read with wevtutil, becomes runs. Parsing is plain Go and is
// tested on any platform; only the agent running on Windows calls the
// tools.
package schtasks

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Limits of what is read from the tools.
const (
	// MaxTasks is the most tasks read from one listing.
	MaxTasks = 5000
	// maxXMLBytes bounds the output of one tool run.
	maxXMLBytes = 64 << 20
)

// Task is a scheduled task, as schtasks exports it.
type Task struct {
	// Path is the task's full name, e.g. \Backups\Nightly.
	Path         string
	Registration struct {
		Description string `xml:"Description"`
		Author      string `xml:"Author"`
		URI         string `xml:"URI"`
	} `xml:"RegistrationInfo"`
	Triggers   Triggers `xml:"Triggers"`
	Principals struct {
		Principal []struct {
			ID      string `xml:"id,attr"`
			UserID  string `xml:"UserId"`
			GroupID string `xml:"GroupId"`
		} `xml:"Principal"`
	} `xml:"Principals"`
	Settings struct {
		Enabled *bool `xml:"Enabled"`
	} `xml:"Settings"`
	Actions struct {
		Context string `xml:"Context,attr"`
		Exec    []struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
		} `xml:"Exec"`
		ComHandler []struct {
			ClassID string `xml:"ClassId"`
		} `xml:"ComHandler"`
		SendEmail   []struct{} `xml:"SendEmail"`
		ShowMessage []struct{} `xml:"ShowMessage"`
	} `xml:"Actions"`
}

// Enabled reports whether the task may run (Settings/Enabled, true when
// left out).
func (t *Task) Enabled() bool { return t.Settings.Enabled == nil || *t.Settings.Enabled }

// Name is the last part of the task's path.
func (t *Task) Name() string {
	p := strings.TrimRight(t.Path, `\`)
	if i := strings.LastIndexByte(p, '\\'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// Command is the task's actions as one line: each program with its
// arguments, several actions joined by "; ".
func (t *Task) Command() string {
	var parts []string
	for _, e := range t.Actions.Exec {
		cmd := strings.TrimSpace(e.Command)
		if strings.ContainsAny(cmd, " \t") && !strings.HasPrefix(cmd, `"`) {
			cmd = `"` + cmd + `"`
		}
		if args := strings.TrimSpace(e.Arguments); args != "" {
			cmd += " " + args
		}
		parts = append(parts, cmd)
	}
	for _, c := range t.Actions.ComHandler {
		parts = append(parts, "COM handler "+strings.TrimSpace(c.ClassID))
	}
	for range t.Actions.SendEmail {
		parts = append(parts, "send an e-mail")
	}
	for range t.Actions.ShowMessage {
		parts = append(parts, "show a message")
	}
	return strings.Join(parts, "; ")
}

// wellKnownSIDs names the service accounts tasks usually run as.
var wellKnownSIDs = map[string]string{
	"S-1-5-18":     "SYSTEM",
	"S-1-5-19":     "LOCAL SERVICE",
	"S-1-5-20":     "NETWORK SERVICE",
	"S-1-5-32-544": "Administrators",
	"S-1-5-32-545": "Users",
	"S-1-5-4":      "INTERACTIVE",
	"S-1-5-11":     "Authenticated Users",
}

// User is the account (or group) the task runs as: the principal its
// actions use.
func (t *Task) User() string {
	ps := t.Principals.Principal
	for _, p := range ps {
		if t.Actions.Context != "" && p.ID != t.Actions.Context {
			continue
		}
		u := strings.TrimSpace(p.UserID)
		if u == "" {
			u = strings.TrimSpace(p.GroupID)
		}
		if name, ok := wellKnownSIDs[strings.ToUpper(u)]; ok {
			return name
		}
		return u
	}
	return ""
}

// ParseTasks reads the output of `schtasks /query /xml ONE`: a <Tasks>
// document with each <Task> after a comment that holds its path. The
// output is UTF-16 (with or without a byte order mark) or UTF-8, whatever
// its XML declaration says.
func ParseTasks(data []byte) ([]Task, error) {
	dec := xml.NewDecoder(bytes.NewReader(ToUTF8(data)))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var tasks []Task
	lastComment := ""
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return tasks, nil
		}
		if err != nil {
			return tasks, fmt.Errorf("schtasks: %w", err)
		}
		switch tk := tok.(type) {
		case xml.Comment:
			lastComment = strings.TrimSpace(string(tk))
		case xml.StartElement:
			if tk.Name.Local != "Task" {
				continue
			}
			var t Task
			if err := dec.DecodeElement(&t, &tk); err != nil {
				return tasks, fmt.Errorf("schtasks: %w", err)
			}
			t.Path = lastComment
			if !strings.HasPrefix(t.Path, `\`) {
				t.Path = strings.TrimSpace(t.Registration.URI)
			}
			lastComment = ""
			if !strings.HasPrefix(t.Path, `\`) {
				continue // no name: nothing to report it under
			}
			if len(tasks) >= MaxTasks {
				return tasks, fmt.Errorf("schtasks: more than %d tasks, the rest is left out", MaxTasks)
			}
			tasks = append(tasks, t)
		}
	}
}

// ToUTF8 converts the output of a Windows tool to UTF-8: UTF-16 when it
// starts with a byte order mark or looks like UTF-16 ("<" followed by a
// zero byte), else UTF-8 (a BOM dropped), any invalid byte replaced.
func ToUTF8(b []byte) []byte {
	switch {
	case len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE:
		return utf16ToUTF8(b[2:], binary.LittleEndian)
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		return utf16ToUTF8(b[2:], binary.BigEndian)
	case len(b) >= 2 && b[0] != 0 && b[1] == 0:
		return utf16ToUTF8(b, binary.LittleEndian)
	case len(b) >= 2 && b[0] == 0 && b[1] != 0:
		return utf16ToUTF8(b, binary.BigEndian)
	}
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(b) {
		return b
	}
	return bytes.ToValidUTF8(b, []byte("�"))
}

func utf16ToUTF8(b []byte, order binary.ByteOrder) []byte {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = order.Uint16(b[2*i:])
	}
	return []byte(string(utf16.Decode(u)))
}
