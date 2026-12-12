# GPU Bhara

A Bangladesh-specific platform where local GPU owners (hosts) rent out their
PCs for cloud gaming, rendering and, later, AI jobs.

## What is here

Version 0.1 of the **host side**, for a first test with a real host:

- `cmd/gpubhara-host`: the Windows companion app (sign-up, hardware and internet check, earnings, Start renting)
- `cmd/gpubhara-agent`: the background agent (outgoing-only mutual-TLS heartbeat and health report)
- `cmd/gpubhara-server`: a minimal control server to test against, with an admin page

Rent mode, the VM sandbox and payouts are clearly marked stubs. See
[docs/host-app.md](docs/host-app.md) for what is real, what is a stub, and the
default numbers to review.

## Quick start

- Start the test server in one step: [docs/start-test-server.md](docs/start-test-server.md)
- Running a test with a host: [docs/testing-with-a-host.md](docs/testing-with-a-host.md)
- What the host reads: [docs/README-FIRST.txt](docs/README-FIRST.txt)

```bash
go test ./...
scripts/build.sh server-data/host-config.json   # Windows zip + server binaries in dist/
```

Requires Go 1.24 or newer. No other dependencies.

### Try it on one machine (Linux or macOS, for development)

```bash
go build -o bin/ ./cmd/...
bin/gpubhara-server -public-host 127.0.0.1 -dev-otp &
cp server-data/host-config.json bin/
bin/gpubhara-host            # opens the app in your browser
```
