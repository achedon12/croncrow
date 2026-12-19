---
description: Searching Croncrow, jobs, hosts and tags by name and runs by their output, by words or regular expression with filters, from the command palette or the search pages, and the keyboard shortcuts.
---

# Search

Press <kbd>Ctrl</kbd> <kbd>K</kbd> (<kbd>⌘</kbd> <kbd>K</kbd> on a Mac) to open
the command palette and type: it finds **jobs** (command, unit, user, host),
**hosts** and **tags** as you type. Its last entry, **Search in output**,
opens the **Search** page.

The search page also looks through **run output**: a full-text index of the
first 64 KB of each run's output, kept up to date as runs arrive. Results are
the newest runs first, with the line around the match and the matched words
highlighted.

- Words are matched whole, in any order, ignoring case and accents; the last
  word also matches as the start of a longer word once it has 4 letters or
  more (`timeo` finds `timeout`).
- Punctuation separates words: `backup.sh` looks for `backup` followed by
  `sh`.
- At most 10 words and 200 characters.

Run output is only searched for signed-in users, viewers included, among
the runs of their teams: API
tokens cannot, as they cannot read output either. Output searches are limited
to 30 at once, then one per second.

When upgrading from 0.3, existing output is indexed once at startup; on a
large database the first start takes a little longer.

## Output search

The **Output search** page (`/search/output`, from the command palette or the
link under the search page's help line) searches what runs printed with filters: a **job**, a
**host**, a **tag**, a **status** and a **period** (the last 24 hours, 7 days
by default, 30 or 90 days, or every run still kept). Results are grouped by
run, newest first, with the first five matching lines, their line numbers and
the matches highlighted, and how many lines match in all. A line number opens
the run on its job's page with the output scrolled to that line.

Two ways to search:

- **Words**, as above: whole words in the full-text index, so the first
  64 KB of each run's output.
- **Regular expression**, in [RE2 syntax](https://github.com/google/re2/wiki/Syntax)
  (no backreferences or lookarounds), matched line by line over the **whole
  stored output** of each run (up to `CRONCROW_OUTPUT_LIMIT_KB`, 256 KB by
  default), colours and control characters left out, the first 16 KB of a
  very long line. **Ignore case** is an option; `^` and `$` are the start
  and end of a line.

RE2 runs in linear time, so no pattern can make the server spin, and each
search is bounded:

| Limit | Value |
|---|---|
| Pattern | 200 characters, 2000 compiled instructions |
| Runs read per request | 2000 |
| Output read per request | 64 MB |
| Time per request | 3 seconds |
| Results | 50 runs per page, 5 lines shown per run |
| Rate | 30 output searches at once then 1 per second per account; regular expressions also 10 at once then 1 every 5 seconds per account, 4 at once on the server |

When a search reaches one of these limits it shows what it found so far as
**partial results**, says which limit stopped it, and **Continue the search**
picks up from there. A shorter period or a job, host or tag filter goes
further. When the pattern holds plain words (`\bERROR: disk`), only the runs
whose indexed output has them are read, plus the runs with more output than
the index holds or with colours; otherwise every run of the period is read
until a limit.

Only the runs of your teams are searched, and other teams' output is never
read: the filter is part of the database query. Like the rest of output
search, it is for signed-in users only, not API tokens.

## Keyboard shortcuts

Press <kbd>?</kbd> anywhere to list them (or search "shortcuts" in the
command palette):

| Keys | Does |
|---|---|
| <kbd>g</kbd> then <kbd>o</kbd>, <kbd>j</kbd> or <kbd>h</kbd> | Go to the overview, the jobs or the hosts |
| <kbd>/</kbd> | Focus the page's search field, or open the command palette on a page without one |
| <kbd>j</kbd> / <kbd>k</kbd> | Move to the next / previous item of the page's list (jobs, hosts, runs) |
| <kbd>Enter</kbd> | Open the selected item |
| <kbd>Ctrl</kbd> <kbd>K</kbd> | Open the command palette (<kbd>⌘</kbd> <kbd>K</kbd> on a Mac) |
| <kbd>Esc</kbd> | Close a dialog or the palette |

Shortcuts are off while you type in a field, and keys pressed with
<kbd>Ctrl</kbd>, <kbd>⌘</kbd> or <kbd>Alt</kbd> are left to the browser.
