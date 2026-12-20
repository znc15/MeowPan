#!/usr/bin/env bash
# MeowPan One-Click Deployment Script for Oracle Cloud Infrastructure (OCI US-West San Jose / Phoenix)
# Supports OCI Ampere A1 (linux/arm64) and AMD/Intel (linux/amd64) on Ubuntu 22.04/24.04 & Oracle Linux 8/9.
set -euo pipefail

DOMAIN="${1:-}"
BINARY_PATH="${2:-./meowpan}"

if [[ -z "$DOMAIN" ]]; then
  echo "Usage: sudo bash deploy/oci/install-oci.sh <your-domain> [path-to-meowpan-binary]"
  echo "Example: sudo bash deploy/oci/install-oci.sh pan.example.com ./dist/meowpan-linux-arm64"
  exit 1
fi

if [[ $EUID -ne 0 ]]; then
  echo "Please run as root (sudo)."
  exit 1
fi

ARCH=$(uname -m)
echo "[1/6] Detected architecture: ${ARCH}"

echo "[2/6] Opening ports 80/443 on OCI OS firewall (iptables / firewalld / ufw)..."
# Oracle Cloud Ubuntu images ship with restrictive iptables REJECT rules by default!
if command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld; then
  firewall-cmd --permanent --add-service=http
  firewall-cmd --permanent --add-service=https
  firewall-cmd --permanent --add-port=443/udp
  firewall-cmd --reload
else
  iptables -C INPUT -p tcp --dport 80 -j ACCEPT 2>/dev/null || iptables -I INPUT 6 -m state --state NEW -p tcp --dport 80 -j ACCEPT
  iptables -C INPUT -p tcp --dport 443 -j ACCEPT 2>/dev/null || iptables -I INPUT 6 -m state --state NEW -p tcp --dport 443 -j ACCEPT
  iptables -C INPUT -p udp --dport 443 -j ACCEPT 2>/dev/null || iptables -I INPUT 6 -m state --state NEW -p udp --dport 443 -j ACCEPT
  if command -v netfilter-persistent >/dev/null 2>&1; then
    netfilter-persistent save
  fi
  if command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
    ufw allow 80/tcp
    ufw allow 443/tcp
    ufw allow 443/udp
  fi
fi

echo "[3/6] Creating meowpan system user & data directories..."
id -u meowpan >/dev/null 2>&1 || useradd --system --home /var/lib/meowpan --shell /usr/sbin/nologin meowpan
mkdir -p /opt/meowpan /etc/meowpan /var/lib/meowpan
chown -R meowpan:meowpan /var/lib/meowpan /opt/meowpan

echo "[4/6] Installing MeowPan single binary (with embedded frontend)..."
if [[ ! -f "$BINARY_PATH" ]]; then
  echo "Binary not found at ${BINARY_PATH}. Build it first via: node scripts/build-release.mjs --goos=linux --goarch=$( [[ "$ARCH" == "aarch64" ]] && echo arm64 || echo amd64 )"
  exit 1
fi
install -m 0755 "$BINARY_PATH" /usr/local/bin/meowpan

echo "[5/6] Generating production environment & systemd unit..."
if [[ ! -f /etc/meowpan/meowpan.env ]]; then
  MASTER_KEY=$(openssl rand -hex 32)
  cat >/etc/meowpan/meowpan.env <<EOF
MEOWPAN_ENV=production
MEOWPAN_DOMAIN=${DOMAIN}
MEOWPAN_BASE_URL=https://${DOMAIN}
MEOWPAN_ALLOWED_ORIGINS=https://${DOMAIN}
MEOWPAN_ADDR=127.0.0.1:8080
MEOWPAN_ROLE=all
MEOWPAN_TRUSTED_PROXY=127.0.0.1
MEOWPAN_WEB_MODE=embedded
MEOWPAN_COOKIE_SECURE=true
MEOWPAN_COOKIE_SAMESITE=lax
MEOWPAN_DATA_DIR=/var/lib/meowpan
MEOWPAN_MASTER_KEY=${MASTER_KEY}
MEOWPAN_FEATURE_REGISTRATION=true
MEOWPAN_FEATURE_DOWNLOAD=true
MEOWPAN_FEATURE_DRIVE=true
MEOWPAN_FEATURE_OFFLINE=false
MEOWPAN_FEATURE_BILLING=false
EOF
  chmod 0600 /etc/meowpan/meowpan.env
  chown meowpan:meowpan /etc/meowpan/meowpan.env
fi

cp deploy/oci/meowpan.service /etc/systemd/system/meowpan.service
systemctl daemon-reload
systemctl enable --now meowpan

echo "[6/6] Configuring Caddy 2 automatic HTTPS (HTTP/3 QUIC)..."
if ! command -v caddy >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then
    apt-get update -qq
    apt-get install -y -qq debian-keyring debian-archive-keyring apt-transport-https curl
    curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
    curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' > /etc/apt/sources.list.d/caddy-stable.list
    apt-get update -qq && apt-get install -y -qq caddy
  else
    echo "Please install Caddy 2 manually for your distro and point ${DOMAIN} -> 127.0.0.1:8080."
  fi
fi

if command -v caddy >/dev/null 2>&1; then
  if [[ -f /etc/caddy/Caddyfile ]]; then
    cp -a /etc/caddy/Caddyfile "/etc/caddy/Caddyfile.bak.$(date -u +%Y%m%dT%H%M%SZ)"
  fi
  {
    printf '%s {\n' "${DOMAIN}"
    cat <<'EOF'
    # Exclude streaming single-file downloads/previews, WebDAV, direct links, sync, WOPI, SSE, and Range requests
    # from compression so strong ETags, Accept-Ranges, Content-Length, and 206 byte ranges stay intact.
    @compressible {
        header !Range
        not path_regexp meowpan_no_encode ^(/d/|/dav/|/api/v1/(jobs/stream$|desktop/windows$|files/archive$|sync/files/[^/]+$|share-submissions/[^/]+$|files/[^/]+/(download|preview|versions/[^/]+/download)$|public/shares/[^/]+/(download|preview|archive)$|wopi/files/[^/]+/contents$|drive/connections/[^/]+/files/[^/]+/download$))
    }
    encode @compressible zstd gzip

    header {
        Strict-Transport-Security "max-age=31536000; includeSubDomains"
        ?X-Content-Type-Options "nosniff"
        ?Referrer-Policy "strict-origin-when-cross-origin"
        -Server
    }

    # Unconditionally overwrite X-Real-IP with {remote_host} (client IP without port) for MEOWPAN_TRUSTED_PROXY=127.0.0.1.
    reverse_proxy 127.0.0.1:8080 {
        header_up X-Real-IP {remote_host}
        flush_interval -1
        transport http {
            read_timeout 10m
            write_timeout 10m
            dial_timeout 10s
        }
    }
}
EOF
  } >/etc/caddy/Caddyfile
  caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
  systemctl enable --now caddy
  systemctl reload caddy
fi

echo ""
echo "MeowPan deployed! Remember to open TCP 80/443 and UDP 443 in your OCI VCN Subnet Security List."
echo "Open https://${DOMAIN}/login — the FIRST registered account automatically becomes system admin."
