---
description: Searching Croncrow, jobs, hosts and tags by name and runs by their output, from the command palette or the search page, and the keyboard shortcuts.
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

Run output is only searched for signed-in users, viewers included: API
tokens cannot, as they cannot read output either. Output searches are limited
to 30 at once, then one per second.

When upgrading from 0.3, existing output is indexed once at startup; on a
large database the first start takes a little longer.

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
