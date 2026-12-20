---
description: Public status pages in Croncrow, a read-only page showing chosen jobs and tags with their state and uptime, incidents and planned maintenance, with a history and Atom and RSS feeds, at a secret address you can revoke.
---

# Status pages

A status page shows a few jobs to people who have no account: customers, the
rest of the company, a wall screen. It is **off until you create one**.

Admins create them in **Status pages**:

- a **title**;
- **items**: a job, or a tag (all the jobs carrying it, on any host), each with
  the **label** the public sees. The label is all they see of it: write
  "Nightly backup", not the command.

Each page gets a random address, such as
`https://croncrow.example.com/status/3kN9…`, to share with the people
concerned.

## What the page shows

For each item, and nothing else:

- its label;
- its state now: running as expected, failing, missed a run, or no data (for
  a tag, the worst state of its jobs);
- one bar per day for the last 30 days, coloured by that day's outcome, and
  the success rate over the period.

The page never shows a host name, a command, a schedule, run output, a user
or anything else about the jobs. Runs started by hand are left out.

## Announcements

Since 1.0.0, a page also tells its readers about **incidents** and **planned
maintenance**. Open **Announcements** on a page's card in **Status pages**:
everyone in the page's team reads them, **editors and admins of the team**
post, change and delete them.

- An **incident** has a title and a timeline of **updates**, each with a
  state and a message: *investigating*, *identified*, *monitoring*,
  *resolved*. Post an update as things move; *resolved* closes it (a later
  update opens it again).
- A **maintenance** has a title, an optional description and a **window**
  (start and end, in your time zone; the page shows UTC). It is *scheduled*
  before the window, *in progress* during it and *completed* after it, by
  itself: nothing to do when it starts or ends.

On the public page, the current incidents and the scheduled or ongoing
maintenance come **first**, above the jobs; announcements over in the last
30 days come below them (ten at most), and **History** lists everything of
the last 90 days at `/status/<id>/history`.

The text is plain: the page shows it as written, line breaks kept, without
any formatting or links. Everything there is public, so write for people
outside the team, without host names or commands. The name of who posted is
shown to the team only, never on the page.

### Feeds

Each page has an **Atom** feed (`/status/<id>/feed.atom`) and an **RSS**
feed (`/status/<id>/feed.rss`) of its announcements, linked from the page
for feed readers. They hold the 50 announcements that changed last; a
maintenance counts as changed when it starts and when it ends, so readers
see it move. Their links are absolute, built from the
[public URL](./configuration.md) (or the address the page was opened at
without one).

The feeds and the history are at the page's secret address: **New address**
moves them too, and the old ones stop working at once.

### Limits

- Title: 150 characters on one line; message or description: 5,000
  characters.
- An incident has at most 50 updates.
- A maintenance lasts at most 31 days and starts within a year of now.
- A page keeps at most 200 announcements. Those over for more than a year
  are deleted when a new one is posted on the page; past 200, delete old ones
  first.
- Posting, changing and deleting are recorded in the
  [audit log](./audit-log.md), with the title, never the text.

## Security

- **Secret address, revocable**: the address is 32 random characters. Change
  it with **New address** (the old one stops working at once), or delete the
  page.
- **Its own strict policy**: the page is made on the server, without any
  script, with a `Content-Security-Policy` that only allows its own style
  sheet, no frames, no forms, and no referrer sent.
- **Rate-limited**: 60 requests at once, then 1 per second, per address,
  for the page, its history and its feeds together. None is ever cached, so
  a revoked address stops working at once.
- Search engines are asked not to index it (`noindex`).
- It follows the visitor's language (`Accept-Language`) when it is one of
  Croncrow's: English, French, Italian, Spanish, German, Portuguese, Dutch,
  Polish or Japanese.
