package cli

import (
	"bufio"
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

// maxConfigFile is the largest file the server takes.
const maxConfigFile = 1 << 20

func runConfigExport(ctx context.Context, c *client, _ any, _ []string) error {
	data, err := c.do(ctx, http.MethodGet, "/api/config/export", nil, "")
	if err != nil {
		return err
	}
	_, err = c.out.Write(data)
	return err
}

type diffOptions struct{ prune, exitCode bool }

func diffFlags(fs *flag.FlagSet) any {
	o := &diffOptions{}
	fs.BoolVar(&o.prune, "prune", false, "also delete what the file's sections do not list")
	fs.BoolVar(&o.exitCode, "exit-code", false, "exit with 5 when the file differs from the server")
	return o
}

type applyOptions struct{ prune, yes bool }

func applyFlags(fs *flag.FlagSet) any {
	o := &applyOptions{}
	fs.BoolVar(&o.prune, "prune", false, "also delete what the file's sections do not list")
	fs.BoolVar(&o.yes, "yes", false, "apply without asking")
	fs.BoolVar(&o.yes, "y", false, "short for --yes")
	return o
}

// importResult is the server's answer to an import.
type importResult struct {
	Changes []struct {
		Kind   string `json:"kind"`
		Key    string `json:"key"`
		Action string `json:"action"`
		Fields []struct {
			Field  string `json:"field"`
			Old    any    `json:"old"`
			New    any    `json:"new"`
			Secret bool   `json:"secret"`
		} `json:"fields"`
	} `json:"changes"`
	Created   int  `json:"created"`
	Updated   int  `json:"updated"`
	Deleted   int  `json:"deleted"`
	Unchanged int  `json:"unchanged"`
	Applied   bool `json:"applied"`
}

// readFile reads a configuration file, or stdin for "-".
func (c *client) readFile(name string) ([]byte, error) {
	var r io.Reader
	if name == "-" {
		r = c.in
	} else {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxConfigFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxConfigFile {
		return nil, fmt.Errorf("%s is larger than 1 MB", name)
	}
	return data, nil
}

func (c *client) importConfig(ctx context.Context, data []byte, dryRun, prune bool) ([]byte, *importResult, error) {
	path := fmt.Sprintf("/api/config/import?dry_run=%t&prune=%t", dryRun, prune)
	body, err := c.do(ctx, http.MethodPost, path, bytes.NewReader(data), "application/yaml")
	if err != nil {
		return nil, nil, err
	}
	var res importResult
	return body, &res, json.Unmarshal(body, &res)
}

func value(v any) string {
	switch t := v.(type) {
	case nil:
		return "(none)"
	case string:
		if t == "" {
			return `""`
		}
		return t
	case []any:
		parts := make([]string, len(t))
		for i, p := range t {
			parts[i] = fmt.Sprint(p)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprint(v)
}

// printDiff shows the changes: + created, ~ updated, - deleted.
func (c *client) printDiff(res *importResult) {
	for _, ch := range res.Changes {
		sign := map[string]string{"create": "+", "update": "~", "delete": "-"}[ch.Action]
		fmt.Fprintf(c.out, "%s %s %s\n", sign, cell(strings.ReplaceAll(ch.Kind, "_", " ")), cell(ch.Key))
		for _, f := range ch.Fields {
			if f.Secret {
				fmt.Fprintf(c.out, "    %s: (secret, changed)\n", cell(f.Field))
				continue
			}
			fmt.Fprintf(c.out, "    %s: %s -> %s\n", cell(f.Field), cell(value(f.Old)), cell(value(f.New)))
		}
	}
	fmt.Fprintf(c.out, "%d to create, %d to update, %d to delete, %d unchanged.\n", res.Created, res.Updated, res.Deleted, res.Unchanged)
}

func runConfigDiff(ctx context.Context, c *client, flags any, args []string) error {
	o := flags.(*diffOptions)
	data, err := c.readFile(args[0])
	if err != nil {
		return err
	}
	body, res, err := c.importConfig(ctx, data, true, o.prune)
	if err != nil {
		return err
	}
	if c.json {
		err = c.printJSON(json.RawMessage(body))
	} else {
		c.printDiff(res)
	}
	if err == nil && o.exitCode && len(res.Changes) > 0 {
		return codeError{code: ExitChanges}
	}
	return err
}

func runConfigApply(ctx context.Context, c *client, flags any, args []string) error {
	o := flags.(*applyOptions)
	data, err := c.readFile(args[0])
	if err != nil {
		return err
	}
	if !o.yes && args[0] == "-" {
		return usagef("reading the file from stdin, give --yes: there is no way to ask")
	}
	_, res, err := c.importConfig(ctx, data, true, o.prune)
	if err != nil {
		return err
	}
	if len(res.Changes) == 0 {
		if c.json {
			return c.printJSON(res)
		}
		fmt.Fprintln(c.out, "Nothing to change.")
		return nil
	}
	if !c.json {
		c.printDiff(res)
	}
	if !o.yes {
		fmt.Fprint(c.errOut, "Apply these changes? [y/N] ")
		line, _ := bufio.NewReader(c.in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			return codeError{ExitError, "nothing applied"}
		}
	}
	body, res, err := c.importConfig(ctx, data, false, o.prune)
	if err != nil {
		return err
	}
	if c.json {
		return c.printJSON(json.RawMessage(body))
	}
	fmt.Fprintf(c.out, "Applied: %d created, %d updated, %d deleted.\n", res.Created, res.Updated, res.Deleted)
	return nil
}
