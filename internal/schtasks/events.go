package schtasks

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Channel is the event log holding the task history.
const Channel = "Microsoft-Windows-TaskScheduler/Operational"

// Event ids of the task history that make runs.
const (
	EventTaskStarted       = 100 // an instance of the task started
	EventTaskStartFailed   = 101 // the task could not start
	EventTaskCompleted     = 102 // the instance finished
	EventActionStartFailed = 103 // an action could not start
	EventActionCompleted   = 201 // an action finished, with its exit code
)

// Event is one task history record.
type Event struct {
	RecordID uint64
	ID       int
	Time     time.Time
	// TaskName is the task's path, e.g. \Backups\Nightly.
	TaskName string
	// Instance identifies one run of the task (a GUID, lower case,
	// without braces); empty when the event has none.
	Instance string
	// ResultCode: the action's exit code (201), or the error that stopped
	// the task or action from starting (101, 103).
	ResultCode *uint32
}

type rawEvent struct {
	System struct {
		EventID       int    `xml:"EventID"`
		EventRecordID uint64 `xml:"EventRecordID"`
		TimeCreated   struct {
			SystemTime string `xml:"SystemTime,attr"`
		} `xml:"TimeCreated"`
		Correlation struct {
			ActivityID string `xml:"ActivityID,attr"`
		} `xml:"Correlation"`
	} `xml:"System"`
	EventData struct {
		Data []struct {
			Name  string `xml:"Name,attr"`
			Value string `xml:",chardata"`
		} `xml:"Data"`
	} `xml:"EventData"`
}

// ParseEvents reads the output of `wevtutil qe ... /f:xml`: <Event>
// elements one after the other, without a root element. Events of other
// ids, or without a time or task name, are skipped. They are returned in
// record order.
func ParseEvents(data []byte) ([]Event, error) {
	dec := xml.NewDecoder(bytes.NewReader(ToUTF8(data)))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var out []Event
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("wevtutil: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Event" {
			continue
		}
		var raw rawEvent
		if err := dec.DecodeElement(&raw, &se); err != nil {
			return out, fmt.Errorf("wevtutil: %w", err)
		}
		if ev, ok := toEvent(raw); ok {
			out = append(out, ev)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].RecordID < out[j].RecordID })
	return out, nil
}

func toEvent(raw rawEvent) (Event, bool) {
	ev := Event{RecordID: raw.System.EventRecordID, ID: raw.System.EventID}
	switch ev.ID {
	case EventTaskStarted, EventTaskStartFailed, EventTaskCompleted, EventActionStartFailed, EventActionCompleted:
	default:
		return ev, false
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw.System.TimeCreated.SystemTime))
	if err != nil {
		return ev, false
	}
	ev.Time = t.UTC()
	for _, d := range raw.EventData.Data {
		v := strings.TrimSpace(d.Value)
		switch d.Name {
		case "TaskName":
			ev.TaskName = v
		case "InstanceId", "TaskInstanceId":
			ev.Instance = guid(v)
		case "ResultCode":
			// Result codes come as unsigned (0x8004131F) or signed
			// (-2147216609) 32-bit values; anything wider is not one.
			if n, err := strconv.ParseInt(v, 0, 64); err == nil && n >= math.MinInt32 && n <= math.MaxUint32 {
				code := uint32(n & 0xFFFFFFFF)
				ev.ResultCode = &code
			}
		}
	}
	if ev.Instance == "" {
		ev.Instance = guid(raw.System.Correlation.ActivityID)
	}
	if ev.TaskName == "" || ev.RecordID == 0 {
		return ev, false
	}
	return ev, true
}

// guid normalises a GUID: lower case, without braces; "" when it is not
// one.
func guid(s string) string {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), "{}"))
	if len(s) != 36 {
		return ""
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return ""
			}
		case (c < '0' || c > '9') && (c < 'a' || c > 'f'):
			return ""
		}
	}
	return s
}
