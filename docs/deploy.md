# Triển khai LiveBoard

Hai đường deploy, **dùng chung một image** `ghcr.io/xhoang0509/liveboard` do GitHub
Actions build:

| Đường | Free? | 24/7? | Domain | Dùng khi |
|---|---|---|---|---|
| **Render** (Docker, free plan) | ✅ | ❌ sleep sau ~15' không traffic | `*.onrender.com` | Muốn có URL công khai trong 5 phút |
| **Oracle Always Free** (Ampere A1) | ✅ vĩnh viễn | ✅ | domain riêng (DuckDNS/is-a.dev) | Muốn relay chạy liên tục, có SQLite bền |

Image bắt buộc **1 container**: Go relay serve luôn `web/dist` ở cùng port, frontend
gọi `/api` + `/ws` bằng đường dẫn tương đối nên không cần cấu hình base URL.

## Biến môi trường

Container đọc các biến sau (xem [`docker/entrypoint.sh`](../docker/entrypoint.sh)):

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `PORT` | `8080` | Render tự inject |
| `DB_PATH` | `/app/data/liveboard.db` | đặt rỗng `""` để tắt SQLite |
| `EXCHANGE` | `auto` | `auto` / `binance` / `bybit` / `bybit-ge` / `bybit-kz` / `bybit-nl` |
| `ONCHAIN` | `1` | `0` để tắt ingest on-chain (nhẹ RAM/CPU hơn) |
| `MOCK` | `0` | `1` = dữ liệu giả, không cần mạng |

## GitHub Actions

- `.github/workflows/ci.yml` — `go vet`, `go test ./...`, `npm ci && npm run build`.
- `.github/workflows/docker.yml` — build đa kiến trúc (`linux/amd64` + `linux/arm64`,
  arm64 cho Oracle A1), push GHCR với tag `latest` / `sha-xxxxxxx` / `vX.Y.Z`,
  rồi kích hoạt deploy (nếu đã cấu hình secret).

### Luồng làm việc: chỉ merge qua PR, không push thẳng `main`

`main` được bảo vệ (branch protection): không push trực tiếp, không force push,
phải qua PR và checks xanh.

```
git switch -c feat/ten-viec
git commit -am "feat: ..."
git push -u origin feat/ten-viec
gh pr create --base main --fill
#  checks: go vet + test / frontend typecheck + build / docker build (amd64, không push)
gh pr merge --squash --delete-branch
#  merge xong -> push vào main -> build amd64+arm64 -> push GHCR -> deploy
```

| Sự kiện | Build | Push GHCR | Deploy |
|---|---|---|---|
| Mở/cập nhật PR vào `main` | amd64 (kiểm Dockerfile) | ❌ | ❌ |
| PR được merge vào `main` | amd64 + arm64 | ✅ `latest`, `sha-…` | ✅ (nếu có secret) |
| Push tag `v1.2.3` | amd64 + arm64 | ✅ `1.2.3`, `1.2` | ❌ |

Lợi ích: mọi thay đổi đều có diff + review + check trước khi lên production, revert
bằng một commit merge mới thay vì `reset` lịch sử `main`.

Bật/tắt lại protection bằng CLI:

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

Chạy đúng một lần: **Settings → Actions → General → Workflow permissions** để
`Read and write permissions` (cần cho `GITHUB_TOKEN` push package).

### Secrets

| Secret | Dùng cho | Cách lấy |
|---|---|---|
| `RENDER_DEPLOY_HOOK_URL` | deploy Render | Render → service → **Settings → Deploy Hook** |
| `VM_HOST` | deploy Oracle | IP công khai của VM |
| `VM_USER` | deploy Oracle | `ubuntu` |
| `VM_SSH_KEY` | deploy Oracle | private key (dạng OpenSSH) được phép SSH vào VM |

Thiếu secret nào thì job tương ứng chỉ in nhắc rồi thoát — pipeline vẫn xanh.

## 1. Render (nhanh, free)

```bash
# image phải public để Render/Oracle pull được
# GitHub → Packages → liveboard → Package settings → Change visibility → Public
```

1. Render → **New → Blueprint** → chọn repo này (`render.yaml` đã có sẵn:
   Docker, `plan: free`, `region: singapore`, health check `/api/health`).
   Render **tự build từ Dockerfile** mỗi lần push `main`; image GHCR là để dùng cho
   Oracle hoặc chạy tay.
2. (Tuỳ chọn) Muốn Actions chủ động kích hoạt deploy: **Settings → Deploy Hook** →
   copy URL → GitHub repo → **Settings → Secrets and variables → Actions** → thêm
   `RENDER_DEPLOY_HOOK_URL`.
3. Push lên `main` → Actions chạy test → build image → Render deploy.

Lưu ý của free plan:

- Sleep sau ~15 phút không có traffic, request đầu tiên chậm ~50s.
- Không có disk bền: `data/liveboard.db` mất sau mỗi lần deploy. SQLite ở đây chỉ là
  cache (nến 1d/1w + history indicator), để nguyên cũng được; muốn tắt hẳn thì đặt
  `DB_PATH` rỗng.
- Chọn region **singapore**: `binance.com`/`bybit.com` hay bị chặn ở US.

## 2. Oracle Cloud Always Free (24/7)

1. Tạo VM: **Ampere A1 (arm64)**, Ubuntu 22.04+, 1 OCPU / 6GB là dư (free 4 OCPU/24GB).
2. Console → **Networking → VCN → Security Lists → Default** → thêm Ingress:
   TCP `80` và `443` từ `0.0.0.0/0` (Oracle chặn sẵn ở đây, không chỉ iptables).
3. Domain free: DuckDNS (`liveboard.duckdns.org`) hoặc `is-a.dev`, trỏ A record về IP VM.
4. SSH vào VM:

```bash
git clone https://github.com/xhoang0509/liveboard.git
cd liveboard/deploy/oracle
DOMAIN=liveboard.duckdns.org ./setup.sh
```

Script cài Docker, mở 80/443 trên iptables, copy compose + Caddyfile vào `~/liveboard`,
tạo `.env`, pull image và `up -d`. Caddy tự xin Let's Encrypt cho `DOMAIN`.

Sau đó thêm 3 secret `VM_HOST` / `VM_USER` / `VM_SSH_KEY`, và mỗi lần push `main`
Actions sẽ tự pull image mới + restart:

```
ssh <user>@<host> "cd ~/liveboard && IMAGE=ghcr.io/xhoang0509/liveboard:latest docker compose pull liveboard && docker compose up -d"
```

SQLite nằm ở `~/liveboard/data` (bind mount) nên sống qua mọi lần deploy.
Log: `docker compose logs -f liveboard`.

## Kiểm tra sau khi deploy

```bash
curl -fsS https://<domain>/api/health
# {"clients":0,"exchange":"bybit-ge","focuses":0,"mock":false,"status":"live","tickers":319}
```

- `status` phải là `live`; nếu `down` thì upstream bị chặn — đổi `EXCHANGE` hoặc region.
- Mở trình duyệt: chart + order book phải chạy, DevTools → Network → `ws` status `101`.

## Build / chạy tại máy

```bash
docker build -t liveboard .
docker run --rm -p 8080:8080 -v "$PWD/data:/app/data" liveboard
# mock, không cần mạng:
docker run --rm -p 8080:8080 -e MOCK=1 liveboard
```
