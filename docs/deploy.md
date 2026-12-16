# Deploying LiveBoard

Two deployment paths, **sharing one image** `ghcr.io/xhoang0509/liveboard` built by
GitHub Actions:

| Path | Free? | 24/7? | Domain | Use when |
|---|---|---|---|---|
| **Render** (Docker, free plan) | ✅ | ❌ sleeps after ~15 min idle | [liveboard-8hyn.onrender.com](https://liveboard-8hyn.onrender.com/) | You want a public URL in 5 minutes |
| **Oracle Always Free** (Ampere A1) | ✅ forever | ✅ | your own domain (DuckDNS/is-a.dev) | You want the relay to run continuously with durable SQLite |

The image is deliberately **a single container**: the Go relay also serves `web/dist`
on the same port, and the frontend calls `/api` and `/ws` with relative paths, so there
is no base URL to configure.

## Environment variables

The container reads (see [`docker/entrypoint.sh`](../docker/entrypoint.sh)):

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | injected by Render |
| `DB_PATH` | `/app/data/liveboard.db` | set to `""` to disable SQLite |
| `EXCHANGE` | `auto` | `auto` / `binance` / `bybit` / `bybit-ge` / `bybit-kz` / `bybit-nl` |
| `ONCHAIN` | `1` | `0` disables on-chain ingestion (lighter on RAM/CPU) |
| `MOCK` | `0` | `1` = fake data, no network needed |

## GitHub Actions

- `.github/workflows/ci.yml` — `go vet`, `go test ./...`, `npm ci && npm run build`.
- `.github/workflows/docker.yml` — multi-arch build (`linux/amd64` + `linux/arm64`,
  arm64 for Oracle A1), push to GHCR with `latest` / `sha-xxxxxxx` / `vX.Y.Z` tags,
  then trigger deployment (when the secrets are configured).

### Working flow: merge through PRs, never push to `main`

`main` is protected: no direct pushes, no force pushes, PR + green checks required.

```
git switch -c feat/some-work
git commit -m "feat: ..."
git push -u origin feat/some-work
gh pr create --base main --fill
#  checks: go vet + test / frontend typecheck + build / docker build (amd64, no push)
gh pr merge --squash --delete-branch
#  after merge -> push to main -> amd64+arm64 build -> push GHCR -> deploy
```

| Event | Build | Push GHCR | Deploy |
|---|---|---|---|
| PR opened/updated against `main` | amd64 (validates the Dockerfile) | ❌ | ❌ |
| PR merged into `main` | amd64 + arm64 | ✅ `latest`, `sha-…` | ✅ (if secrets exist) |
| Tag `v1.2.3` pushed | amd64 + arm64 | ✅ `1.2.3`, `1.2` | ❌ |

Every change gets a diff, review and checks before reaching production, and a bad
release is reverted with a new commit instead of rewriting `main`'s history.

Re-apply protection with the CLI:

```bash
gh api -X PUT repos/xhoang0509/liveboard/branches/main/protection \
  -f 'required_status_checks[strict]=true' \
  -f 'required_status_checks[contexts][]=go vet + test' \
  -f 'required_status_checks[contexts][]=frontend typecheck + build' \
  -f 'required_status_checks[contexts][]=docker build' \
  -f 'enforce_admins=false' \
  -F 'required_pull_request_reviews[required_approving_review_count]=0' \
  -F 'restrictions=null' \
  -F 'allow_force_pushes=false' \
  -F 'allow_deletions=false'
```

Required job names must stay stable — `docker build` is deliberately not
interpolated with the ref, otherwise the required check can never match.

One-time setup: **Settings → Actions → General → Workflow permissions** →
`Read and write permissions` (needed so `GITHUB_TOKEN` can push packages).

### Secrets

| Secret | Used by | Where to get it |
|---|---|---|
| `RENDER_DEPLOY_HOOK_URL` | Render deploy | Render → service → **Settings → Deploy Hook** |
| `VM_HOST` | Oracle deploy | the VM's public IP |
| `VM_USER` | Oracle deploy | `ubuntu` |
| `VM_SSH_KEY` | Oracle deploy | OpenSSH private key allowed to SSH into the VM |

A missing secret only makes that job print a reminder and exit — the pipeline stays green.

## 1. Render (fast, free)

```bash
# the package must be public so Render/Oracle can pull it
# GitHub → Packages → liveboard → Package settings → Change visibility → Public
```

1. Render → **New → Blueprint** → pick this repo (`render.yaml` already sets Docker,
   `plan: free`, `region: singapore`, health check `/api/health`).
   Render **builds from the Dockerfile** on every push to `main`; the GHCR image is
   for Oracle or manual runs.
2. (Optional) To let Actions trigger deployments: **Settings → Deploy Hook** → copy the
   URL → GitHub repo → **Settings → Secrets and variables → Actions** → add
   `RENDER_DEPLOY_HOOK_URL`.
3. Push to `main` → Actions runs tests → builds the image → Render deploys.

Free plan caveats:

- Sleeps after ~15 minutes without traffic; the first request takes ~50s.
- No persistent disk: `data/liveboard.db` is lost on every deploy. SQLite here is only
  a cache (1d/1w candles + indicator history), so it is fine to leave as is; set
  `DB_PATH` empty to disable it entirely.
- Pick region **singapore**: `binance.com` / `bybit.com` are often blocked from US IPs.

## 2. Oracle Cloud Always Free (24/7)

1. Create a VM: **Ampere A1 (arm64)**, Ubuntu 22.04+, 1 OCPU / 6 GB is plenty
   (the free allowance is 4 OCPU / 24 GB).
2. Console → **Networking → VCN → Security Lists → Default** → add Ingress rules:
   TCP `80` and `443` from `0.0.0.0/0` (Oracle blocks these by default; opening
   iptables alone is not enough).
3. Free domain: DuckDNS (`liveboard.duckdns.org`) or `is-a.dev`, pointing an A record
   at the VM IP.
4. SSH into the VM:

```bash
git clone https://github.com/xhoang0509/liveboard.git
cd liveboard/deploy/oracle
DOMAIN=liveboard.duckdns.org ./setup.sh
```

The script installs Docker, opens 80/443 in iptables, copies compose + Caddyfile into
`~/liveboard`, creates `.env`, pulls the image and runs `up -d`. Caddy obtains a
Let's Encrypt certificate for `DOMAIN`.

Then add the three secrets `VM_HOST` / `VM_USER` / `VM_SSH_KEY`; every push to `main`
makes Actions pull the new image and restart:

```
ssh <user>@<host> "cd ~/liveboard && IMAGE=ghcr.io/xhoang0509/liveboard:latest docker compose pull liveboard && docker compose up -d"
```

SQLite lives in `~/liveboard/data` (bind mount) and survives deployments.
Logs: `docker compose logs -f liveboard`.

## Verifying a deployment

```bash
curl -fsS https://<domain>/api/health
# {"clients":0,"exchange":"bybit-ge","focuses":0,"mock":false,"status":"live","tickers":319}
```

- `status` must be `live`; `down` means the upstream is blocked — change `EXCHANGE`
  or the region.
- In the browser: chart and order book must be live; DevTools → Network → `ws` shows
  status `101`.

## Building and running locally

```bash
docker build -t liveboard .
docker run --rm -p 8080:8080 -v "$PWD/data:/app/data" liveboard
# fake data, no network:
docker run --rm -p 8080:8080 -e MOCK=1 liveboard
```
