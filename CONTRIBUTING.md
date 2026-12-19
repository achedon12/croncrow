# Contributing

Thanks for wanting to improve Croncrow. Bug reports, cron daemon quirks,
documentation and code are all welcome.

## Before you start

- **Bugs**: open an issue with the server and agent versions, the distribution
  and cron daemon of the host, and the steps to reproduce. For anything
  security-related, use
  [private reporting](https://github.com/achedon12/croncrow/security/advisories/new) instead.
- **Features**: open an issue first, so we can agree on the approach before you
  spend time on it. Small fixes can go straight to a pull request.
- **A cron daemon or distribution that is read wrong**: the most useful report
  is the crontab line (or timer unit) and the log lines it produces, with
  anything private replaced.

## Development setup

The repository holds the server and the agent (Go, `cmd/` and `internal/`), the
web interface (React + TypeScript, `web/`) and the documentation site
(VitePress, `docs/`). The server embeds the built interface, so the interface
is built first.

You need:

- **Go 1.27**, installed locally, or nothing but Docker: every Go command below
  also runs in the official image, for example
  `docker run --rm -v "$PWD:/src" -w /src golang:1 go test ./...`;
- **Node.js 22 or later** with npm, for the interface and the docs.

```bash
git clone https://github.com/achedon12/croncrow.git
cd croncrow
make ui        # npm ci + npm run build in web/, output in web/dist
make build     # the server and the agent, in bin/
make test      # Go tests
make lint      # go vet, gofmt, golangci-lint and the interface's lint
```

The agent's `.deb` and `.rpm` (in `packaging/`) are built with nfpm through
Docker: `make packages` builds them for every architecture into `bin/packages/`,
and `make test-packages` installs, upgrades and removes them in Debian, Ubuntu
and Rocky Linux containers (`SYSTEMD=1 sh scripts/test-packages.sh …` does the
same with systemd running).

Run the server against a throwaway data folder:

```bash
CRONCROW_DATA_DIR=./data ./bin/croncrow
```

and open <http://localhost:8080>. Every setting is in the
[configuration reference](docs/api.md).

### The web interface

```bash
cd web
npm ci
npm run dev        # Vite dev server, proxies /api to the Go server on :8080
npm run lint
npm run typecheck
npm test           # Vitest
npm run test:e2e   # Playwright, against a real server and a fake agent
```

### The documentation site

```bash
cd docs
npm ci
npm run docs:dev    # http://localhost:5173/croncrow/
npm run docs:build
```

### The OpenAPI document

`internal/api/openapi.json` describes every route of the route table
(`routes()` in `internal/api/server.go`) in OpenAPI 3.1. It is written by
hand, served at `/api/openapi.json`, and the docs build the
[API reference](https://achedon12.github.io/croncrow/api-reference) page
from it. A new route gets an operation there, in the same change:

- the path with its `{parameters}` (a `{name...}` pattern is `{name}`), and
  the method in lower case;
- its keys in this order: `tags` (one of the document's tags), `summary`,
  `description` (ending with the `Access:` line the others have),
  `operationId` (the handler's name), `x-croncrow-access` (`public`,
  `agent`, `read`, `user`, `team` or `admin`, as in the route table),
  `x-croncrow-scopes` (`["read"]` for an `accessRead` route, the scope of
  `tokenScopes` for a scoped one, left out otherwise), `parameters`,
  `requestBody`, `responses`, `security`;
- new objects under `components/schemas`, with the JSON names of the Go
  struct.

`go test ./internal/api/` fails, listing the routes missing from the document
or no longer in the route table, when they differ, and checks the access
levels, scopes, references, path parameters and layout (two-space indents).

## Making a change

1. Fork, then create a branch from `develop` (the default branch; `main` is
   what is released): `git checkout -b fix/cronie-cmdend origin/develop`.
2. Make the change, with tests when behaviour changes. A parser change comes
   with the crontab or log sample that motivated it, as a test fixture.
3. Before pushing:
   - `gofmt -l .` prints nothing, `go vet ./...` and `go test -race ./...` pass;
   - in `web/`: `npm run lint && npm run typecheck && npm test`;
   - `make e2e` for anything a user can see.
4. Open a pull request against `develop`, as a draft while you work on it,
   then mark it "Ready for review". Pull requests are squash-merged.

## Commit messages

[Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/):
`type(scope): summary`, in the imperative, lower case, no final period.

| Type | For |
|---|---|
| `feat` | something a user can see or use |
| `fix` | a bug fix |
| `docs` | documentation only |
| `test` | tests only |
| `refactor` | code change that neither fixes a bug nor adds a feature |
| `perf` | a performance improvement |
| `build` | Dockerfile, Makefile, dependencies |
| `ci` | GitHub Actions workflows |
| `chore` | anything else |

Scopes are optional: `agent`, `server`, `ui`, `alerts`, `docs`…
Examples: `feat(agent): read cronie's CMDEND lines`,
`fix(ui): keep the log search when the page refreshes`.

User-visible changes also get a line in the `## [Unreleased]` section of
[CHANGELOG.md](CHANGELOG.md).

## The few rules that matter

- **Nothing changes on a monitored server without an explicit opt-in.** The
  agent reads; the only write it may make is the per-job full tracking edit the
  admin asked for, with a backup, and only when `allow_crontab_edits` is true.
  Any change near that code needs tests for the revert path too.
- **The agent only connects out.** No listening socket on monitored hosts.
- **Every API route checks its caller**: the admin session for `/api`, the
  host's own key for `/api/agent`. A host's key never reads another host's data.
- **Light stays light.** No external database, no message broker, no CGO.
  Discuss new dependencies in the issue first.

By contributing, you agree that your contributions are licensed under the
[MIT License](LICENSE) and that you follow the [code of conduct](CODE_OF_CONDUCT.md).
