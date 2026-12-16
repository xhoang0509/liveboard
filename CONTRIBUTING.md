# Contributing

## Language

Everything written **for readers or reviewers** is in English:

- commit messages
- pull request titles and descriptions
- documentation (`README.md`, `docs/**`)
- issue and backlog item text

Code comments follow the existing per-package style (currently Vietnamese, matching the
surrounding code) — keep a file consistent with itself.

## Workflow

`main` is protected: no direct pushes, no force pushes. Every change goes through a pull
request with green checks.

```bash
git switch -c feat/short-name       # feat/ fix/ chore/ docs/ refactor/
git commit -m "feat: ..."           # Conventional Commits, English
git push -u origin feat/short-name
gh pr create --base main --fill
gh pr merge --squash --delete-branch
```

Required checks (`go vet + test`, `frontend typecheck + build`, `docker build`) must pass.
The PR template checklist is not optional — if a box cannot be ticked, say why in the PR.

## Commit messages

Conventional Commits, imperative mood, English, subject ≤ 72 characters. Explain *why* in the
body when the change is not self-evident; keep line length around 72 for the body too.

```
fix(upstream): probe binance with a real klines call

Binance answers 418 for datacenter IPs while the WS still opens, so a
WS-only probe picked a dead source on Render.
```

## Before opening a PR

```bash
make test     # go test ./...
make web      # tsc --noEmit + vite build (frontend changes)
make dev      # or make dev-mock — actually look at the UI
```

Never commit generated files: `bin/`, `web/dist/`, `web/node_modules/`, `data/`, `tmp/`.

## Changing deploy surface

If you add a flag, environment variable, endpoint or deployment step, update
[`docs/deploy.md`](docs/deploy.md) and the `README.md` in the same PR.
