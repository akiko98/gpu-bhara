#!/usr/bin/env bash
# Sets up the GPU Bhara test control server on a fresh Ubuntu or Debian VPS.
#
# Run it on the VPS with one line:
#
#   curl -fsSL https://raw.githubusercontent.com/akiko98/gpu-bhara/main/scripts/setup-server.sh | sudo bash
#
# It downloads the ready-made server, runs it as a service that restarts by
# itself, and prints the admin page address and password. Running it again
# updates the server and keeps all data.
set -euo pipefail

RELEASE="${GPUBHARA_RELEASE:-https://github.com/akiko98/gpu-bhara/releases/latest/download}"
PORT="${GPUBHARA_PORT:-8443}"
DATA=/var/lib/gpubhara
BIN=/usr/local/bin/gpubhara-server

say() { printf '\n\033[1;32m==> %s\033[0m\n' "$*"; }
die() { printf '\n\033[1;31mError: %s\033[0m\n' "$*" >&2; exit 1; }

[[ $(id -u) -eq 0 ]] || die "run this as root (put sudo in front)"
command -v systemctl >/dev/null || die "this script needs a Linux with systemd (Ubuntu 22.04 or 24.04 recommended)"
command -v curl >/dev/null || { apt-get update -qq && apt-get install -y -qq curl; }

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "unsupported processor $(uname -m)" ;;
esac

say "Finding this server's public IP address"
IP="${GPUBHARA_PUBLIC_HOST:-}"
if [[ -z "$IP" ]]; then
  IP=$(curl -fsS4 --max-time 10 https://api.ipify.org || curl -fsS4 --max-time 10 https://ifconfig.me || true)
fi
[[ -n "$IP" ]] || die "could not find the public IP; run again with GPUBHARA_PUBLIC_HOST=your.ip in front of bash"
echo "Public address: $IP"

say "Downloading the server"
curl -fL --retry 3 -o "$BIN.new" "$RELEASE/gpubhara-server-linux-$ARCH"
chmod 755 "$BIN.new" && mv "$BIN.new" "$BIN"

id gpubhara >/dev/null 2>&1 || useradd --system --home-dir "$DATA" --shell /usr/sbin/nologin gpubhara
install -d -o gpubhara -g gpubhara -m 700 "$DATA"

say "Downloading the host app (it is offered on the admin page)"
curl -fL --retry 3 -o "$DATA/GPUBhara-Host.zip" "$RELEASE/GPUBhara-Host.zip"
chown gpubhara:gpubhara "$DATA/GPUBhara-Host.zip"

TOKEN_FILE="$DATA/ADMIN-PASSWORD.txt"
if [[ ! -s "$TOKEN_FILE" ]]; then
  say "Creating the admin password"
  runuser -u gpubhara -- "$BIN" -data "$DATA" -reset-admin-token | awk '{print $NF}' > "$TOKEN_FILE"
  chmod 600 "$TOKEN_FILE"
fi
TOKEN=$(cat "$TOKEN_FILE")

say "Installing the service"
cat > /etc/systemd/system/gpubhara.service <<EOF
[Unit]
Description=GPU Bhara control server (test)
After=network-online.target
Wants=network-online.target

[Service]
User=gpubhara
WorkingDirectory=$DATA
ExecStart=$BIN -data $DATA -addr :$PORT -public-host $IP -dev-otp
Restart=always
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=$DATA
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable gpubhara >/dev/null 2>&1
systemctl restart gpubhara

if command -v ufw >/dev/null && ufw status | grep -q "Status: active"; then
  say "Opening port $PORT in the firewall"
  ufw allow "$PORT/tcp" >/dev/null
fi

say "Checking that it runs"
for _ in $(seq 1 20); do
  if curl -fsk --max-time 2 "https://127.0.0.1:$PORT/api/v1/ping" >/dev/null 2>&1; then OK=1; break; fi
  sleep 1
done
[[ "${OK:-}" == 1 ]] || { journalctl -u gpubhara -n 30 --no-pager; die "the server did not start (log above)"; }

cat <<EOF

================================================================
  GPU Bhara test server is running.

  1. Open the admin page in your browser:
       https://$IP:$PORT/admin
     Your browser will warn that the connection is not private.
     That is expected (the server uses its own certificate):
     click "Advanced", then "Continue" / "Proceed".

  2. Paste this admin password:
       $TOKEN

  3. Press "Download GPUBhara-Host.zip" and send that file to
     your host. It already contains this server's settings.

  If the page does not open, port $PORT/tcp is blocked by your
  VPS provider's firewall: allow it in their control panel.

  The password is also saved in $TOKEN_FILE
  To see the server log:   journalctl -u gpubhara -f
================================================================
EOF
