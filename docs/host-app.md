# Host app: how version 0.1 works

Design sources: the draft architecture doc ("Provider agent" and "Host app and
network security in depth") and the draft product plan. Both are drafts, so
every number below that came from a guess is listed under
[Defaults to review](#defaults-to-review).

## Parts

| Part | Program | Runs on | What it does |
| --- | --- | --- | --- |
| Companion app | `GPU Bhara Host.exe` (`cmd/gpubhara-host`) | Host's Windows | Sign-up, hardware and internet check, earnings, payout account, Start renting |
| Agent | `gpubhara-agent.exe` (`cmd/gpubhara-agent`) | Host's Windows, in the background | Enrols the PC, sends a heartbeat every 10 s, renews its certificate |
| Control server | `gpubhara-server` (`cmd/gpubhara-server`) | A VPS | Accounts, OTP, node certificates, heartbeats, hardware reports, earnings ledger, admin page |

The app's window is a Microsoft Edge app window showing pages served by the
app itself on `127.0.0.1`. That keeps the app a single Go program with no
installer or runtime to add, and Edge is on every Windows 10/11 PC. If Edge
is missing it falls back to the default browser.

## What is real and what is a stub

| Feature | Status |
| --- | --- |
| Sign-up with name, mobile number and OTP | Real, except SMS: **stub** (`-dev-otp` shows the code in the app) |
| Hardware check: GPU, VRAM, RAM, disks/SSD, free space, CPU virtualisation, network adapter, laptop/battery, TPM | Real (PowerShell/WMI, registry and `nvidia-smi`; no admin rights needed) |
| Internet check: download, upload, latency, jitter | Real (Cloudflare speed test, falling back to the control server) |
| Tier and earnings estimate | Real calculation on guessed numbers |
| Agent: outgoing-only mutual TLS, enrolment, 24 h certificates, renewal, revocation on re-enrol | Real |
| Heartbeat: state, GPU temperature/load/memory/power (NVIDIA), battery/UPS state | Real. AMD telemetry not yet |
| Start/Stop renting | Real on the server (node marked available); the PC itself: **stub** |
| Rent mode (restart into the locked Linux image) | **Stub**: `internal/stubs/rentmode` |
| VM sandbox (GPU passthrough, one renter per GPU) | **Stub**: `internal/stubs/sandbox` |
| Payouts (bKash/Nagad/bank) | **Stub**: `internal/stubs/payments`. The payout account is saved; no money moves |
| Earnings | Real ledger; only admin "test credit" adds to it until sessions exist |
| Code signing, installer, auto-update | Not yet |
| Bangla interface | Not yet |

## Security in this version

- The agent and the app only make **outgoing** connections. The agent never
  listens on a port. The app listens on `127.0.0.1` only, checks the `Host`
  header and needs a random per-launch token, so web pages and other PCs
  cannot reach it.
- The control server has its own CA. The app and agent trust **only** that CA
  (pinned through `host-config.json`), so a fake server cannot pretend to be
  GPU Bhara.
- The agent proves who it is with a client certificate (mutual TLS 1.3). The
  certificate is valid for 24 hours and renewed automatically. Enrolling the
  PC again revokes older certificates.
- Account tokens are random 256-bit values, stored hashed on the server.
  OTPs expire after 5 minutes, allow 5 tries and are rate-limited per phone
  and per IP.
- Nothing in this version runs renter code on the host's PC.

Known gaps to close before real renters: the node key is a file in
`%LOCALAPPDATA%\GPUBhara` (the design keeps it in the TPM inside rent mode);
binaries are unsigned; the server keeps state in one JSON file; the admin page
uses the server's own CA, so browsers warn about it.

## Protocol

App and agent talk JSON over HTTPS. Types are in `internal/api`.

| Endpoint | Auth | Used by |
| --- | --- | --- |
| `POST /api/v1/auth/otp/request`, `/verify` | none (rate-limited) | app |
| `GET /api/v1/me/dashboard`, `POST /api/v1/me/hardware`, `POST /api/v1/me/renting`, `PUT /api/v1/me/payout`, `POST /api/v1/me/signout` | account token | app |
| `POST /api/v1/nodes/enroll` | account token + CSR | agent |
| `POST /agent/v1/heartbeat`, `POST /agent/v1/renew` | node certificate (mutual TLS) | agent |
| `GET /api/v1/ping`, `GET /api/v1/speed/down`, `POST /api/v1/speed/up` | none | app (latency, speed fallback) |
| `GET /admin`, `/api/admin/*` | admin token | you |

Local files on the host, in `%LOCALAPPDATA%\GPUBhara`: `host-config.json`,
`account.json`, `node.key`, `node.crt`, `node.json`, `hardware.json`,
`agent-status.json`, `logs\`.

## Defaults to review

All in `internal/hwcheck/hwcheck.go` (`Requirements`) unless noted.

| Default | Value | Where it came from |
| --- | --- | --- |
| Minimum VRAM | 6 GB (render only); 8 GB for gaming (Standard, 1080p); 10 GB+ Performance | Architecture doc says 8 GB = 1080p tier; 6 GB and 10 GB cut-offs are guesses |
| Minimum RAM | 16 GB (32 GB recommended) | Guess |
| Free disk | 150 GB minimum to test, 500 GB recommended | Doc says 500 GB free SSD; lowered for the test |
| Internet | 30 Mbps down / 20 Mbps up minimum, 50 Mbps up recommended | Doc says 50 Mbps symmetric; lowered for the test |
| Latency | Good under 30 ms, warning over 40 ms | Doc: gaming nodes under ~30 ms |
| Speed-test server | speed.cloudflare.com (has a Dhaka location) until the Dhaka relay exists | `internal/netcheck` |
| Renter price per hour | Performance Tk 65, Standard Tk 37, Render Tk 20 | Product plan ranges (Tk 60-70, 35-40, 15-45) |
| Platform fee | 20 % | Product plan (still open) |
| Payout hold | 7 days | Architecture doc |
| Heartbeat | every 10 s; offline after 35 s | Architecture doc (10 s) |
| Node certificate | 24 hours, renewed when under 12 hours left | Architecture doc (24 h) |
| Agent start with Windows | Per-user Run key, on after sign-up | Choice for an installer-free test; a Windows service comes with the signed installer |
| Server storage | One JSON file | Fine for a handful of hosts; move to PostgreSQL before launch |
