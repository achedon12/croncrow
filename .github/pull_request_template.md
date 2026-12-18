## What and why

<!-- What does this change, and what problem does it solve? Link the issue. -->

## How it was tested

<!-- Distribution and cron daemon if the agent is involved (e.g. Debian 13, cron 3.0pl1). -->

## Checklist

- [ ] `gofmt -l .` is empty, `go vet ./...` and `go test -race ./...` pass
- [ ] In `web/`: `npm run lint && npm run typecheck && npm test` pass
- [ ] Nothing on a monitored host changes without the per-job opt-in (see [CONTRIBUTING.md](https://github.com/achedon12/croncrow/blob/develop/CONTRIBUTING.md#the-few-rules-that-matter))
- [ ] New text is in English and French
- [ ] Docs and `CHANGELOG.md` updated if behaviour or configuration changed
