---
description: How to contribute to Croncrow, set up the Go and React development environment, run the tests, and write commit messages.
---

# Contributing

Bug reports, cron daemon quirks, documentation and code are all welcome. The
full guide, with the rules every pull request follows, is
[CONTRIBUTING.md](../CONTRIBUTING.md) in the repository.

## The useful reports

- **A job that is read wrong**: the crontab line or timer unit, and the log lines
  it produces, with the distribution and cron daemon. Replace anything private.
- **A security issue**: never in a public issue. Use
  [private vulnerability reporting](https://github.com/achedon12/croncrow/security/advisories/new).

## Development setup in short

You need Go 1.27 (or only Docker: the official `golang:1` image runs every Go
command) and Node.js 22 or later.

```bash
git clone https://github.com/achedon12/croncrow.git
cd croncrow
make ui      # builds the interface in web/dist, which the server embeds
make build   # the server and the agent
make test    # Go tests
make lint    # linters
make e2e     # Playwright end-to-end tests
make packages       # the agent's .deb and .rpm (nfpm, through Docker)
make test-packages  # installs, upgrades and removes them in containers
```

The interface, alone:

```bash
cd web && npm ci
npm run dev
npm run lint && npm run typecheck && npm test
```

This documentation site:

```bash
cd docs && npm ci
npm run docs:dev
```

## Conventions

- Branch from `develop` (the default branch); `main` is what is released.
- [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/):
  `feat(agent): read cronie's CMDEND lines`, `fix(ui): …`, `docs: …`.
- Tests with every behaviour change, and a line in the changelog's
  `[Unreleased]` section for anything users notice.
- Pull requests target `develop` and are squash-merged.

The [architecture](./architecture.md) explains how the server, the agent and
the interface fit together.
