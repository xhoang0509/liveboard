#!/usr/bin/env bash
# Dựng LiveBoard trên Oracle Cloud Always Free (Ubuntu, Ampere A1 arm64).
# Chạy trên VM, trong thư mục chứa file này:
#   DOMAIN=liveboard.duckdns.org ./setup.sh
set -euo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_DIR="$HOME/liveboard"
export IMAGE="${IMAGE:-ghcr.io/xhoang0509/liveboard:latest}"

say() { printf '\n==> %s\n' "$*"; }

# ---------- docker ----------
if ! command -v docker >/dev/null 2>&1; then
  say "cài docker"
  curl -fsSL https://get.docker.com | sudo sh
fi
if docker info >/dev/null 2>&1; then
  DK="docker"
else
  DK="sudo docker"
fi

# ---------- mở cổng (Oracle Ubuntu chặn sẵn ở iptables) ----------
say "mở 80/443 trên firewall của VM"
sudo iptables -I INPUT 1 -p tcp --dport 80 -j ACCEPT 2>/dev/null || true
sudo iptables -I INPUT 1 -p tcp --dport 443 -j ACCEPT 2>/dev/null || true
if command -v netfilter-persistent >/dev/null 2>&1; then
  sudo netfilter-persistent save >/dev/null 2>&1 || true
fi

# ---------- app ----------
say "chuẩn bị $APP_DIR"
mkdir -p "$APP_DIR/data"
cp "$DIR/docker-compose.yml" "$DIR/Caddyfile" "$APP_DIR/"

if [ ! -f "$APP_DIR/.env" ]; then
  cp "$DIR/.env.example" "$APP_DIR/.env"
  [ -n "${DOMAIN:-}" ] && sed -i "s|^DOMAIN=.*|DOMAIN=$DOMAIN|" "$APP_DIR/.env"
  say "đã tạo $APP_DIR/.env — kiểm tra lại DOMAIN rồi chạy lại script"
  exit 0
fi

if grep -q '^DOMAIN=liveboard.example.com' "$APP_DIR/.env"; then
  if [ -n "${DOMAIN:-}" ]; then
    sed -i "s|^DOMAIN=.*|DOMAIN=$DOMAIN|" "$APP_DIR/.env"
  else
    echo "Sửa DOMAIN trong $APP_DIR/.env trước đã (domain phải trỏ về IP của VM)." >&2
    exit 1
  fi
fi

cd "$APP_DIR"
say "pull + up ($IMAGE)"
$DK compose pull liveboard || say "không pull được GHCR — nếu package private thì: echo \$GITHUB_TOKEN | $DK login ghcr.io -u <user> --password-stdin"
$DK compose up -d

say "xong"
$DK compose ps
echo "Kiểm tra: curl -fsS https://$(grep '^DOMAIN=' .env | cut -d= -f2)/api/health"
