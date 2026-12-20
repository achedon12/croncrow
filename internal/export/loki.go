package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/version"
)

// lokiSender pushes to Loki's push API, one request per batch.
type lokiSender struct {
	url      string
	tenant   string
	auth     string
	username string
	secret   string
	client   *http.Client
}

// permanentError is a delivery Loki refused for the events themselves
// (400: too old, out of order, too large…): sending them again would
// fail again, so they are dropped.
type permanentError struct{ msg string }

func (e permanentError) Error() string { return e.msg }

type lokiStream struct {
	Stream map[string]string `json:"stream"`
	Values [][2]string       `json:"values"`
}

// lokiLabels are an event's stream labels: few values each, as Loki
// wants; everything else is in the line.
func lokiLabels(e *Event) map[string]string {
	l := map[string]string{"app": appName, "kind": e.Kind, "level": levelName(e.Severity)}
	if e.Host != "" {
		l["host"] = cut(e.Host, 255)
	}
	return l
}

// lokiLine is an event's log line: a JSON object of its message, fields
// and output, for LogQL's json parser.
func lokiLine(e *Event) string {
	m := make(map[string]string, len(e.Fields)+3)
	for k, v := range e.Fields {
		m[k] = v
	}
	m["kind"], m["msg"] = e.Kind, e.Message
	if e.Output != "" {
		m["output"] = e.Output
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// lokiBody is the push API's JSON body for events: their streams, by
// labels.
func lokiBody(events []Event) map[string][]lokiStream {
	byKey := map[string]*lokiStream{}
	var keys []string
	for i := range events {
		e := &events[i]
		labels := lokiLabels(e)
		names := make([]string, 0, len(labels))
		for k := range labels {
			names = append(names, k)
		}
		sort.Strings(names)
		var key strings.Builder
		for _, k := range names {
			key.WriteString(k + "\x00" + labels[k] + "\x00")
		}
		s := byKey[key.String()]
		if s == nil {
			s = &lokiStream{Stream: labels}
			byKey[key.String()] = s
			keys = append(keys, key.String())
		}
		s.Values = append(s.Values, [2]string{strconv.FormatInt(e.Time.UnixNano(), 10), lokiLine(e)})
	}
	streams := make([]lokiStream, 0, len(keys))
	for _, k := range keys {
		streams = append(streams, *byKey[k])
	}
	return map[string][]lokiStream{"streams": streams}
}

func (l *lokiSender) Send(ctx context.Context, events []Event) error {
	body, err := json.Marshal(lokiBody(events))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, PushURL(l.url), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "croncrow/"+version.Version)
	if l.tenant != "" {
		req.Header.Set("X-Scope-OrgID", l.tenant)
	}
	switch l.auth {
	case AuthBasic:
		req.SetBasicAuth(l.username, l.secret)
	case AuthBearer:
		req.Header.Set("Authorization", "Bearer "+l.secret)
	}
	res, err := l.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(res.Body, 512))
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 == 2 {
		return nil
	}
	msg := fmt.Sprintf("Loki answered %d", res.StatusCode)
	if t := logsafe.String(strings.TrimSpace(string(text))); t != "" && res.StatusCode != http.StatusUnauthorized && res.StatusCode != http.StatusForbidden {
		msg += ": " + cut(t, 200)
	}
	if res.StatusCode == http.StatusBadRequest {
		return permanentError{msg}
	}
	return errors.New(msg)
}

func (l *lokiSender) Close() { l.client.CloseIdleConnections() }
