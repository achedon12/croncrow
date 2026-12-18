---
description: Public status pages in Croncrow, a read-only page showing chosen jobs and tags with their state and uptime, at a secret address you can revoke.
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

## Security

- **Secret address, revocable**: the address is 32 random characters. Change
  it with **New address** (the old one stops working at once), or delete the
  page.
- **Its own strict policy**: the page is made on the server, without any
  script, with a `Content-Security-Policy` that only allows its own style
  sheet, no frames, no forms, and no referrer sent.
- **Rate-limited**: 60 requests at once, then 1 per second, per address. It
  is never cached, so a revoked address stops working at once.
- Search engines are asked not to index it (`noindex`).
- It follows the visitor's language when it is one of Croncrow's.
