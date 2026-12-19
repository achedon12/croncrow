package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// maxKeyFile bounds a file holding a Healthchecks.io API key.
const maxKeyFile = 4 << 10

type importOptions struct {
	keyEnv, keyFile, baseURL string
	team                     int64
	apply                    bool
}

func healthchecksFlags(fs *flag.FlagSet) any {
	o := &importOptions{}
	fs.StringVar(&o.keyEnv, "api-key-env", "", "the environment variable holding the Healthchecks.io API key")
	fs.StringVar(&o.keyFile, "api-key-file", "", "a file holding the Healthchecks.io API key")
	fs.StringVar(&o.baseURL, "base-url", "", "the https address of a self-hosted Healthchecks instance (default https://healthchecks.io; the token's owner must be a server admin)")
	importCommonFlags(fs, o)
	return o
}

func cronitorFlags(fs *flag.FlagSet) any {
	o := &importOptions{}
	importCommonFlags(fs, o)
	return o
}

func importCommonFlags(fs *flag.FlagSet, o *importOptions) {
	fs.Int64Var(&o.team, "team", 0, "the id of the team the checks join (needed when the token's owner edits several)")
	fs.BoolVar(&o.apply, "apply", false, "create the checks (without it, only show what would be created)")
}

// checkImport is the server's answer to an import.
type checkImport struct {
	DryRun bool `json:"dry_run"`
	Items  []struct {
		SourceID   string `json:"source_id"`
		SourceName string `json:"source_name"`
		Action     string `json:"action"`
		Reason     *struct {
			Message string `json:"message"`
		} `json:"reason"`
		Notes []struct {
			Message string `json:"message"`
		} `json:"notes"`
		Check *struct {
			Name          string   `json:"name"`
			PeriodSeconds *int     `json:"period_seconds"`
			Schedule      string   `json:"schedule"`
			Timezone      string   `json:"timezone"`
			GraceMinutes  int      `json:"grace_minutes"`
			Tags          []string `json:"tags"`
		} `json:"check"`
		ID int64 `json:"id"`
	} `json:"items"`
	Create  int `json:"create"`
	Skip    int `json:"skip"`
	Exists  int `json:"exists"`
	Created int `json:"created"`
}

// apiKey reads the Healthchecks.io key from the variable or the file:
// never from the command line, where other users of the machine see it.
func (c *client) apiKey(o *importOptions) (string, error) {
	switch {
	case (o.keyEnv == "") == (o.keyFile == ""):
		return "", usagef("give the API key with --api-key-env VAR or --api-key-file FILE")
	case o.keyEnv != "":
		key := strings.TrimSpace(c.getenv(o.keyEnv))
		if key == "" {
			return "", usagef("%s is empty or not set", o.keyEnv)
		}
		return key, nil
	}
	f, err := os.Open(o.keyFile)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxKeyFile+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxKeyFile {
		return "", usagef("%s is too large for an API key", o.keyFile)
	}
	key := strings.TrimSpace(string(data))
	if key == "" {
		return "", usagef("%s is empty", o.keyFile)
	}
	return key, nil
}

func runImportHealthchecks(ctx context.Context, c *client, flags any, _ []string) error {
	o := flags.(*importOptions)
	key, err := c.apiKey(o)
	if err != nil {
		return err
	}
	body := map[string]any{"api_key": key, "dry_run": !o.apply}
	if o.baseURL != "" {
		body["base_url"] = o.baseURL
	}
	return c.importChecks(ctx, "/api/import/healthchecks", body, o)
}

func runImportCronitor(ctx context.Context, c *client, flags any, args []string) error {
	o := flags.(*importOptions)
	data, err := c.readFile(args[0])
	if err != nil {
		return err
	}
	return c.importChecks(ctx, "/api/import/cronitor", map[string]any{"content": string(data), "dry_run": !o.apply}, o)
}

func (c *client) importChecks(ctx context.Context, path string, body map[string]any, o *importOptions) error {
	if o.team < 0 {
		return usagef("--team must be a team id")
	}
	if o.team > 0 {
		body["team_id"] = o.team
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	answer, err := c.do(ctx, http.MethodPost, path, bytes.NewReader(data), "application/json")
	if err != nil {
		return err
	}
	if c.json {
		return c.printJSON(json.RawMessage(answer))
	}
	var res checkImport
	if err := json.Unmarshal(answer, &res); err != nil {
		return err
	}
	rows := make([][]string, 0, len(res.Items))
	for _, it := range res.Items {
		name, expected, grace, tags := it.SourceName, "-", "-", "-"
		if name == "" {
			name = it.SourceID
		}
		var why []string
		if it.Reason != nil {
			why = append(why, it.Reason.Message)
		}
		if ch := it.Check; ch != nil {
			name = ch.Name
			expected = ch.Schedule
			if ch.PeriodSeconds != nil {
				expected = "every " + period(*ch.PeriodSeconds)
			} else if ch.Timezone != "" {
				expected += " (" + ch.Timezone + ")"
			}
			grace = fmt.Sprintf("%dm", ch.GraceMinutes)
			tags = orDash(strings.Join(ch.Tags, ","))
		}
		for _, n := range it.Notes {
			why = append(why, n.Message)
		}
		id := "-"
		if it.ID != 0 {
			id = fmt.Sprint(it.ID)
		}
		rows = append(rows, []string{it.Action, id, name, expected, grace, tags, orDash(strings.Join(why, "; "))})
	}
	if err := c.table("ACTION\tID\tNAME\tEXPECTED\tGRACE\tTAGS\tNOTES", rows); err != nil {
		return err
	}
	if res.DryRun {
		fmt.Fprintf(c.out, "%d to create, %d skipped, %d already there. Nothing created: give --apply to create them.\n", res.Create, res.Skip, res.Exists)
		return nil
	}
	fmt.Fprintf(c.out, "Created %d push checks (%d skipped, %d already there). Their ping URLs are on the Push checks page.\n", res.Created, res.Skip, res.Exists)
	return nil
}

// period writes a number of seconds in the largest whole unit.
func period(s int) string {
	for _, u := range []struct {
		n    int
		name string
	}{{86400, "d"}, {3600, "h"}, {60, "m"}} {
		if s%u.n == 0 {
			return fmt.Sprintf("%d%s", s/u.n, u.name)
		}
	}
	return fmt.Sprintf("%ds", s)
}
