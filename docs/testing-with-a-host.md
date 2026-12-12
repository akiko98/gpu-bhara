# Testing the host app with a real host

> **Easiest way:** follow [start-test-server.md](start-test-server.md). One
> line sets up the server, on your own Windows PC or on a rented VPS, and the
> admin page gives you the host's zip with the settings already inside.
> The rest of this page is the manual way and what to watch during the test.

This is the checklist for running the first test: you run a small control
server, give the host a zip file, and watch their PC check in.

Time needed: about 30 minutes the first time.

## 1. Run the control server

The host's PC must reach the server on one TCP port (8443 by default). The
easiest way is a small Linux VPS (1 vCPU, 1 GB RAM is plenty) with a public
IP. A VPS in Bangladesh, Singapore or Mumbai all work for this test.

On the VPS (with Go 1.24+ installed, or copy the prebuilt
`gpubhara-server-linux-amd64` from `dist/server/`):

```bash
git clone https://github.com/akiko98/gpu-bhara && cd gpu-bhara
go build -o gpubhara-server ./cmd/gpubhara-server
./gpubhara-server -public-host YOUR.VPS.IP -dev-otp
```

Open port 8443/tcp in the VPS firewall (for example `sudo ufw allow 8443/tcp`).

On the first start the server:

- prints an **admin token** once: save it;
- creates `server-data/` with its private CA (`ca.key`, keep it secret) and its state;
- writes `server-data/host-config.json`: the file the host app needs.

`-dev-otp` shows the sign-up code in the app because no SMS gateway is
connected yet. Use it only for testing.

To keep it running after you log out, a systemd unit works:

```ini
# /etc/systemd/system/gpubhara.service
[Unit]
Description=GPU Bhara control server (test)
After=network-online.target

[Service]
WorkingDirectory=/opt/gpu-bhara
ExecStart=/opt/gpu-bhara/gpubhara-server -public-host YOUR.VPS.IP -dev-otp
Restart=always
User=gpubhara

[Install]
WantedBy=multi-user.target
```

Running the server on your own Windows PC also works
(`gpubhara-server-windows-amd64.exe -public-host YOUR.PUBLIC.IP -dev-otp`),
but only if your router forwards port 8443 to it and your ISP gives you a
public IP (many Bangladeshi ISPs use carrier-grade NAT, so a VPS is safer).

## 2. Build the host package

On any machine with Go 1.24+ (Linux, macOS, or Windows with Git Bash):

```bash
scripts/build.sh path/to/host-config.json
```

This makes `dist/GPUBhara-Host-0.1.0.zip` with:

- `GPU Bhara Host.exe`: the app;
- `gpubhara-agent.exe`: the background agent;
- `host-config.json`: which server to use, and its pinned certificate;
- `README-FIRST.txt`: short steps for the host.

If you build without a config, the app asks the host to paste the contents of
`host-config.json` on first start.

## 3. Send it to the host

Send the zip (Google Drive, WhatsApp, Messenger all work). Ask them to follow
`README-FIRST.txt`. Expect the Windows "protected your PC" screen: the
binaries are not code-signed yet.

## 4. Watch it work

Open `https://YOUR.VPS.IP:8443/admin` in your browser. The browser warns
about the certificate because it is signed by the server's own CA; continue
anyway (or import `server-data/ca.crt`). Paste the admin token.

You should see, within a minute of the host signing up:

- their account under **Accounts**;
- their PC under **Host PCs**, state `idle`, last heartbeat a few seconds ago;
- after "Check my PC": GPU, tier and network speed;
- after "Start renting": state `available`;
- GPU temperature and load (NVIDIA only in this version).

Press **+60 min test credit** to put a pretend session in their earnings, so
they can see the Earnings screen work. It is labelled as test credit.

## What to ask the host afterwards

- Did the app open and was sign-up clear?
- Did the hardware check get the graphics card and its memory right? (AMD
  cards in particular: the app reads memory from the registry.)
- What internet speed and latency did it show, and is that what they expect
  from their ISP?
- Did Windows or their antivirus complain about the files?
- Would they leave the agent running all day?

## Troubleshooting

| What you see | Likely cause |
| --- | --- |
| App says the server is not running or the port is closed | Server stopped, or port 8443 blocked in the VPS firewall |
| App says the certificate does not match | `host-config.json` is from a different server, or `server-data/` was deleted (new CA). Rebuild the zip with the new `host-config.json`. |
| Agent "Not running" | Antivirus removed `gpubhara-agent.exe`, or the files were not kept in one folder |
| PC shows `offline` on the admin page | PC asleep or off, or the agent stopped. Settings > Start agent |
| VRAM shows 4 GB on a bigger card | Graphics driver too old to report it; update the driver |

The host's logs are in `%LOCALAPPDATA%\GPUBhara\logs\`.
