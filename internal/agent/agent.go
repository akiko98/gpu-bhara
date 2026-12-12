// Package agent is the host's background agent. It only makes outgoing
// connections: one HTTPS connection to the control server, authenticated in
// both directions (the server's CA is pinned; the agent presents its own node
// certificate). It never listens on a port and never runs renter code.
//
// What it does in this version:
//   - enrols the PC: makes a private key, sends a certificate request with
//     the signed-in host's token, gets a 24-hour node certificate;
//   - sends a heartbeat every 10 s with GPU temperature/load, battery state
//     and what state the host asked for;
//   - renews its certificate before it expires;
//   - when the host presses Start renting, calls rent mode, which is a STUB.
package agent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/akiko98/gpu-bhara/internal/api"
	"github.com/akiko98/gpu-bhara/internal/hostcfg"
	"github.com/akiko98/gpu-bhara/internal/hwcheck"
	"github.com/akiko98/gpu-bhara/internal/pki"
	"github.com/akiko98/gpu-bhara/internal/stubs/rentmode"
)

type Agent struct {
	Version string

	cfg     *hostcfg.Config
	cert    *tls.Certificate
	node    *hostcfg.Node
	started time.Time
	status  hostcfg.AgentStatus
	state   string
	battery batteryCache
	client  *http.Client // mutual-TLS client, rebuilt when the cert changes
}

var errAuth = errors.New("server refused the node certificate")

func New(version string) *Agent {
	return &Agent{Version: version, started: time.Now(), state: api.NodeStateIdle}
}

func (a *Agent) setStatus(f func(s *hostcfg.AgentStatus)) {
	f(&a.status)
	a.status.PID = os.Getpid()
	a.status.Version = a.Version
	a.status.State = a.state
	a.status.UpdatedAt = time.Now()
	if a.node != nil {
		a.status.NodeID = a.node.NodeID
		a.status.CertExpires = a.node.Expires
	}
	if err := hostcfg.WriteJSON("agent-status.json", a.status); err != nil {
		log.Printf("write status: %v", err)
	}
}

// Run blocks until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) {
	log.Printf("agent %s starting, data folder %s", a.Version, hostcfg.Dir())
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		err := a.session(ctx)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			log.Printf("agent: %v", err)
			a.setStatus(func(s *hostcfg.AgentStatus) { s.Connected, s.LastError = false, err.Error() })
		}
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if backoff < time.Minute {
			backoff *= 2
		}
	}
	a.setStatus(func(s *hostcfg.AgentStatus) { s.Connected = false; s.LastError = "agent stopped" })
	log.Printf("agent stopped")
}

// session runs until something fails, then returns so Run can retry.
func (a *Agent) session(ctx context.Context) error {
	cfg, err := hostcfg.LoadConfig()
	if err != nil {
		return fmt.Errorf("waiting for setup: %w", err)
	}
	a.cfg = cfg
	acct, err := hostcfg.LoadAccount()
	if err != nil {
		return errors.New("waiting for the host to sign in in the app")
	}
	if err := a.loadOrEnroll(ctx, acct); err != nil {
		return err
	}
	interval := 10 * time.Second
	for ctx.Err() == nil {
		// Signed out in the app? Stop and wait.
		if _, err := hostcfg.LoadAccount(); err != nil {
			a.node, a.cert = nil, nil
			a.resetClient()
			a.state = api.NodeStateIdle
			return errors.New("signed out; waiting for the host to sign in")
		}
		if time.Until(a.node.Expires) < 12*time.Hour {
			if err := a.renew(ctx); err != nil {
				log.Printf("certificate renewal failed: %v", err)
			}
		}
		resp, err := a.beat(ctx)
		if errors.Is(err, errAuth) {
			// Certificate revoked or expired: enrol again with the account token.
			_ = os.Remove(hostcfg.Path("node.crt"))
			a.cert = nil
			a.resetClient()
			return err
		}
		if err != nil {
			a.setStatus(func(s *hostcfg.AgentStatus) { s.Connected, s.LastError = false, err.Error() })
		} else {
			a.apply(resp.DesiredState)
			a.setStatus(func(s *hostcfg.AgentStatus) {
				s.Connected, s.LastOK, s.LastError = true, time.Now(), ""
				s.DesiredState, s.ServerMessage = resp.DesiredState, resp.Message
			})
			if resp.NextIntervalSec >= 5 && resp.NextIntervalSec <= 300 {
				interval = time.Duration(resp.NextIntervalSec) * time.Second
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(interval):
		}
	}
	return nil
}

// apply moves the agent toward the state the host asked for.
func (a *Agent) apply(desired string) {
	switch {
	case desired == api.NodeStateAvailable && a.state != api.NodeStateAvailable:
		// The real flow restarts the PC into rent mode here.
		if err := rentmode.Enter(); err != nil {
			log.Printf("start renting: %v", err)
		}
		a.state = api.NodeStateAvailable
		a.status.RentModeNote = rentmode.Note
		log.Printf("state: available (test mode, PC stays in Windows)")
	case desired != api.NodeStateAvailable && a.state == api.NodeStateAvailable:
		a.state = api.NodeStateIdle
		a.status.RentModeNote = ""
		log.Printf("state: idle")
	}
}

func (a *Agent) loadOrEnroll(ctx context.Context, acct *hostcfg.Account) error {
	if n, err := hostcfg.LoadNode(); err == nil && time.Until(n.Expires) > time.Minute {
		if c, err := tls.LoadX509KeyPair(hostcfg.Path("node.crt"), hostcfg.Path("node.key")); err == nil {
			a.node, a.cert = n, &c
			a.resetClient()
			return nil
		}
	}
	key, err := loadOrCreateKey()
	if err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	csr, err := pki.NewCSR(key, hostname)
	if err != nil {
		return err
	}
	req := api.EnrollRequest{CSRPEM: string(csr), Hostname: hostname, AgentVersion: a.Version}
	if old, err := hostcfg.LoadNode(); err == nil {
		req.NodeID = old.NodeID
	}
	client, err := a.cfg.HTTPClient(nil, 30*time.Second)
	if err != nil {
		return err
	}
	var resp api.EnrollResponse
	if err := postJSON(ctx, client, a.cfg.ServerURL+"/api/v1/nodes/enroll", acct.Token, req, &resp); err != nil {
		return fmt.Errorf("enrol: %w", err)
	}
	if err := a.saveCert(resp); err != nil {
		return err
	}
	log.Printf("enrolled as %s, certificate valid until %s", resp.NodeID, resp.Expires.Format(time.RFC3339))
	return nil
}

// loadOrCreateKey keeps the node's private key in node.key (only the
// signed-in Windows user can read the app data folder). DEFAULT for this
// version; in rent mode the key is meant to be created inside the TPM.
func loadOrCreateKey() (*ecdsa.PrivateKey, error) {
	if b, err := os.ReadFile(hostcfg.Path("node.key")); err == nil {
		if k, err := pki.ParseKeyPEM(b); err == nil {
			return k, nil
		}
	}
	k, err := pki.NewKey()
	if err != nil {
		return nil, err
	}
	b, err := pki.KeyPEM(k)
	if err != nil {
		return nil, err
	}
	if err := hostcfg.EnsureDir(); err != nil {
		return nil, err
	}
	return k, os.WriteFile(hostcfg.Path("node.key"), b, 0o600)
}

func (a *Agent) saveCert(resp api.EnrollResponse) error {
	if err := os.WriteFile(hostcfg.Path("node.crt"), []byte(resp.CertPEM), 0o600); err != nil {
		return err
	}
	n := &hostcfg.Node{NodeID: resp.NodeID, Expires: resp.Expires}
	if err := hostcfg.WriteJSON("node.json", n); err != nil {
		return err
	}
	c, err := tls.LoadX509KeyPair(hostcfg.Path("node.crt"), hostcfg.Path("node.key"))
	if err != nil {
		return err
	}
	a.node, a.cert = n, &c
	a.resetClient()
	return nil
}

func (a *Agent) resetClient() {
	if a.client != nil {
		a.client.CloseIdleConnections()
	}
	a.client = nil
}

func (a *Agent) renew(ctx context.Context) error {
	key, err := loadOrCreateKey()
	if err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	csr, err := pki.NewCSR(key, hostname)
	if err != nil {
		return err
	}
	client, err := a.cfg.HTTPClient(a.cert, 30*time.Second)
	if err != nil {
		return err
	}
	var resp api.EnrollResponse
	if err := postJSON(ctx, client, a.cfg.ServerURL+"/agent/v1/renew", "", api.RenewRequest{CSRPEM: string(csr)}, &resp); err != nil {
		return err
	}
	log.Printf("certificate renewed until %s", resp.Expires.Format(time.RFC3339))
	return a.saveCert(resp)
}

func (a *Agent) beat(ctx context.Context) (*api.HeartbeatResponse, error) {
	if a.client == nil {
		c, err := a.cfg.HTTPClient(a.cert, 20*time.Second)
		if err != nil {
			return nil, err
		}
		a.client = c
	}
	hb := api.Heartbeat{
		NodeID:       a.node.NodeID,
		AgentVersion: a.Version,
		State:        a.state,
		UptimeSec:    int64(time.Since(a.started).Seconds()),
		GPUs:         gpuTelemetry(ctx),
		SentAt:       time.Now(),
	}
	hb.OnBattery, hb.BatteryPct = a.battery.get(ctx)
	var resp api.HeartbeatResponse
	if err := postJSON(ctx, a.client, a.cfg.ServerURL+"/agent/v1/heartbeat", "", hb, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return fmt.Sprintf("server said %d: %s", e.code, e.msg) }

func postJSON(ctx context.Context, c *http.Client, url, token string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		if token == "" {
			return errAuth
		}
		return &httpError{resp.StatusCode, errorText(body)}
	}
	if resp.StatusCode != 200 {
		return &httpError{resp.StatusCode, errorText(body)}
	}
	return json.Unmarshal(body, out)
}

func errorText(b []byte) string {
	var e struct{ Error string }
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		return e.Error
	}
	return strings.TrimSpace(string(b))
}

// gpuTelemetry reads NVIDIA cards through nvidia-smi. AMD cards report no
// telemetry in this version (would need ADLX); they show as "none".
func gpuTelemetry(ctx context.Context) []api.GPUTelemetry {
	rows, err := hwcheck.NvidiaSMI(ctx, "name,temperature.gpu,utilization.gpu,memory.used,memory.total,power.draw")
	if err != nil {
		return []api.GPUTelemetry{{Source: "none"}}
	}
	var out []api.GPUTelemetry
	for _, r := range rows {
		if len(r) < 6 {
			continue
		}
		f := func(i int) float64 { v, _ := strconv.ParseFloat(strings.TrimSpace(r[i]), 64); return v }
		out = append(out, api.GPUTelemetry{Name: strings.TrimSpace(r[0]), TempC: f(1), UtilPercent: f(2), MemUsedMB: f(3), MemTotalMB: f(4), PowerW: f(5), Source: "nvidia-smi"})
	}
	return out
}

// batteryCache checks the battery/UPS state at most once a minute, because
// it starts PowerShell on Windows.
type batteryCache struct {
	at  time.Time
	on  *bool
	pct *int
}

func (b *batteryCache) get(ctx context.Context) (*bool, *int) {
	if time.Since(b.at) > time.Minute {
		b.on, b.pct = readBattery(ctx)
		b.at = time.Now()
	}
	return b.on, b.pct
}
