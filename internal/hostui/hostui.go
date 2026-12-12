// Package hostui is the host's companion app: a small local web server bound
// to 127.0.0.1 that serves the app's screens and talks to the control server
// on the host's behalf. The window is a Microsoft Edge "app" window (no
// address bar), which every Windows 10/11 PC has.
//
// The local server is only reachable from this PC: it listens on 127.0.0.1,
// checks the Host header (against DNS rebinding) and needs a random token
// that only the window it opened knows.
package hostui

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/akiko98/gpu-bhara/internal/api"
	"github.com/akiko98/gpu-bhara/internal/hostcfg"
	"github.com/akiko98/gpu-bhara/internal/hwcheck"
	"github.com/akiko98/gpu-bhara/internal/netcheck"
	"github.com/akiko98/gpu-bhara/internal/procutil"
	"github.com/akiko98/gpu-bhara/internal/stubs/rentmode"
)

//go:embed index.html
var indexHTML []byte

type App struct {
	Version string
	token   string
	addr    string

	mu       sync.Mutex
	lastPing time.Time
	busy     bool // a check is running
}

type uiInfo struct {
	URL string `json:"url"`
	PID int    `json:"pid"`
}

func New(version string) *App {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return &App{Version: version, token: hex.EncodeToString(b)}
}

// Listen binds a random port on 127.0.0.1.
func (a *App) Listen() (net.Listener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	a.addr = ln.Addr().String()
	return ln, nil
}

func (a *App) URL() string { return "http://" + a.addr + "/#t=" + a.token }

// SaveUIInfo lets a second launch of the app reopen this window.
func (a *App) SaveUIInfo() { _ = hostcfg.WriteJSON("ui.json", uiInfo{URL: a.URL(), PID: os.Getpid()}) }

// ExistingURL returns the URL of an app that is already running, if any.
func ExistingURL() string {
	b, err := os.ReadFile(hostcfg.Path("ui.json"))
	if err != nil {
		return ""
	}
	var u uiInfo
	if json.Unmarshal(b, &u) != nil || !procutil.Alive(u.PID) {
		return ""
	}
	return u.URL
}

func (a *App) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data:")
		_, _ = w.Write(indexHTML)
	})
	api := func(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, a.guard(h)) }
	api("GET /api/state", a.state)
	api("POST /api/ping", a.ping)
	api("POST /api/setup", a.setup)
	api("POST /api/otp/request", a.otpRequest)
	api("POST /api/otp/verify", a.otpVerify)
	api("POST /api/check/hardware", a.checkHardware)
	api("POST /api/check/network", a.checkNetwork)
	api("GET /api/dashboard", a.proxy("GET", "/api/v1/me/dashboard"))
	api("POST /api/renting", a.proxy("POST", "/api/v1/me/renting"))
	api("PUT /api/payout", a.proxy("PUT", "/api/v1/me/payout"))
	api("POST /api/signout", a.signout)
	api("POST /api/agent/start", a.agentStart)
	api("POST /api/autostart", a.autostartSet)
	api("GET /api/logs", a.logs)
	return m
}

// guard enforces the local token and the Host header.
func (a *App) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Host != a.addr {
			http.Error(w, "forbidden", 403)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+a.addr {
			http.Error(w, "forbidden", 403)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Local-Token")), []byte(a.token)) != 1 {
			http.Error(w, "forbidden", 403)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// ---- idle exit ----

func (a *App) ping(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.lastPing = time.Now()
	a.mu.Unlock()
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// WaitIdle returns when the window has been closed for a while (no pings
// for 90 s after the first one), or after 10 minutes if no window ever
// opened. The agent keeps running after the app exits.
func (a *App) WaitIdle(ctx context.Context) {
	start := time.Now()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a.mu.Lock()
		lp, busy := a.lastPing, a.busy
		a.mu.Unlock()
		if busy {
			continue
		}
		if lp.IsZero() && time.Since(start) > 10*time.Minute {
			return
		}
		if !lp.IsZero() && time.Since(lp) > 90*time.Second {
			return
		}
	}
}

// ---- state ----

type stateResp struct {
	Version       string               `json:"version"`
	OS            string               `json:"os"`
	Configured    bool                 `json:"configured"`
	ServerURL     string               `json:"server_url,omitempty"`
	ConfigError   string               `json:"config_error,omitempty"`
	Account       *api.Session         `json:"account,omitempty"`
	Agent         *hostcfg.AgentStatus `json:"agent,omitempty"`
	AgentAlive    bool                 `json:"agent_alive"`
	AgentFound    bool                 `json:"agent_found"`
	Autostart     bool                 `json:"autostart"`
	AutostartOK   bool                 `json:"autostart_supported"`
	Report        *hwcheck.Report      `json:"report,omitempty"`
	Rating        *hwcheck.Rating      `json:"rating,omitempty"`
	RentModeReady bool                 `json:"rent_mode_ready"`
	RentModeNote  string               `json:"rent_mode_note"`
	DataDir       string               `json:"data_dir"`
}

func loadReport() *hwcheck.Report {
	b, err := os.ReadFile(hostcfg.Path("hardware.json"))
	if err != nil {
		return nil
	}
	var r hwcheck.Report
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}

func (a *App) state(w http.ResponseWriter, r *http.Request) {
	s := stateResp{Version: a.Version, OS: runtime.GOOS, DataDir: hostcfg.Dir(), RentModeReady: rentmode.Installed(), RentModeNote: rentmode.Note}
	if c, err := hostcfg.LoadConfig(); err == nil {
		s.Configured, s.ServerURL = true, c.ServerURL
	} else {
		s.ConfigError = err.Error()
	}
	if acct, err := hostcfg.LoadAccount(); err == nil {
		sess := acct.Session
		sess.Token = ""
		s.Account = &sess
	}
	if st, err := hostcfg.LoadAgentStatus(); err == nil {
		s.Agent = st
		s.AgentAlive = procutil.Alive(st.PID) && time.Since(st.UpdatedAt) < 2*time.Minute
	}
	_, err := os.Stat(agentPath())
	s.AgentFound = err == nil
	s.Autostart, s.AutostartOK = autostartEnabled()
	if rep := loadReport(); rep != nil {
		rt := hwcheck.Rate(rep)
		s.Report, s.Rating = rep, &rt
	}
	writeJSON(w, 200, s)
}

// setup accepts the contents of host-config.json pasted into the app, for
// when the file was not put next to the .exe.
func (a *App) setup(w http.ResponseWriter, r *http.Request) {
	var c hostcfg.Config
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&c); err != nil {
		writeErr(w, 400, "That does not look like the contents of host-config.json.")
		return
	}
	if err := hostcfg.SaveConfig(&c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	client, err := c.HTTPClient(nil, 10*time.Second)
	if err == nil {
		var out map[string]any
		if err := do(r.Context(), client, "GET", c.ServerURL+"/api/v1/ping", "", nil, &out); err != nil {
			writeJSON(w, 200, map[string]string{"warning": "Saved, but the server did not answer yet: " + err.Error()})
			return
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- talking to the control server ----

type serverError struct {
	Code int
	Msg  string
}

func (e *serverError) Error() string { return e.Msg }

func do(ctx context.Context, c *http.Client, method, url, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.Do(req)
	if err != nil {
		return friendlyNetErr(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("server error %d", resp.StatusCode)
		}
		return &serverError{resp.StatusCode, e.Error}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func friendlyNetErr(err error) error {
	s := err.Error()
	switch {
	case strings.Contains(s, "certificate"):
		return errors.New("the server's security certificate does not match this app's settings (host-config.json): " + s)
	case strings.Contains(s, "connection refused"), strings.Contains(s, "actively refused"):
		return errors.New("the control server is not running or the port is closed")
	case strings.Contains(s, "timeout"), strings.Contains(s, "deadline"):
		return errors.New("the control server did not answer in time; check the internet connection")
	case strings.Contains(s, "no such host"):
		return errors.New("the control server's address could not be found")
	}
	return err
}

func (a *App) client(timeout time.Duration) (*hostcfg.Config, *http.Client, error) {
	c, err := hostcfg.LoadConfig()
	if err != nil {
		return nil, nil, err
	}
	hc, err := c.HTTPClient(nil, timeout)
	return c, hc, err
}

func relayErr(w http.ResponseWriter, err error) {
	var se *serverError
	if errors.As(err, &se) {
		writeErr(w, se.Code, se.Msg)
		return
	}
	writeErr(w, 502, err.Error())
}

func (a *App) proxy(method, path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, hc, err := a.client(20 * time.Second)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		acct, err := hostcfg.LoadAccount()
		if err != nil {
			writeErr(w, 401, "not signed in")
			return
		}
		var in any
		if method != "GET" {
			var raw json.RawMessage
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&raw); err != nil {
				writeErr(w, 400, "bad request")
				return
			}
			in = raw
		}
		var out json.RawMessage
		if err := do(r.Context(), hc, method, cfg.ServerURL+path, acct.Token, in, &out); err != nil {
			var se *serverError
			if errors.As(err, &se) && se.Code == 401 {
				// Token no longer valid on the server: sign out locally.
				hostcfg.SignOut()
			}
			relayErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}
}

func (a *App) otpRequest(w http.ResponseWriter, r *http.Request) {
	cfg, hc, err := a.client(20 * time.Second)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var req api.OTPRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	var out api.OTPRequestResponse
	if err := do(r.Context(), hc, "POST", cfg.ServerURL+"/api/v1/auth/otp/request", "", req, &out); err != nil {
		relayErr(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (a *App) otpVerify(w http.ResponseWriter, r *http.Request) {
	cfg, hc, err := a.client(20 * time.Second)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var req api.OTPVerify
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	var sess api.Session
	if err := do(r.Context(), hc, "POST", cfg.ServerURL+"/api/v1/auth/otp/verify", "", req, &sess); err != nil {
		relayErr(w, err)
		return
	}
	if err := hostcfg.SaveAccount(sess); err != nil {
		writeErr(w, 500, "could not save sign-in: "+err.Error())
		return
	}
	// Start the agent and turn on start-with-Windows by default.
	agentErr := StartAgent()
	if on, ok := autostartEnabled(); ok && !on {
		if err := setAutostart(true); err != nil {
			log.Printf("autostart: %v", err)
		}
	}
	sess.Token = ""
	resp := map[string]any{"session": sess}
	if agentErr != nil {
		resp["agent_error"] = agentErr.Error()
	}
	writeJSON(w, 200, resp)
}

func (a *App) signout(w http.ResponseWriter, r *http.Request) {
	if cfg, hc, err := a.client(10 * time.Second); err == nil {
		if acct, err := hostcfg.LoadAccount(); err == nil {
			_ = do(r.Context(), hc, "POST", cfg.ServerURL+"/api/v1/me/signout", acct.Token, map[string]any{}, nil)
		}
	}
	hostcfg.SignOut()
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- checks ----

func (a *App) setBusy(b bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if b && a.busy {
		return false
	}
	a.busy = b
	return true
}

func saveReport(r *hwcheck.Report) {
	_ = hostcfg.WriteJSON("hardware.json", r)
}

// uploadReport sends the report to the server when the PC is enrolled. It
// returns a note for the app, or "".
func uploadReport(ctx context.Context, rep *hwcheck.Report) string {
	cfg, err := hostcfg.LoadConfig()
	if err != nil {
		return ""
	}
	acct, err := hostcfg.LoadAccount()
	if err != nil {
		return "Sign in to send these results to GPU Bhara."
	}
	node, err := hostcfg.LoadNode()
	if err != nil {
		return "The background agent has not connected yet, so results were not sent. They will be sent when you check again."
	}
	hc, err := cfg.HTTPClient(nil, 20*time.Second)
	if err != nil {
		return err.Error()
	}
	raw, _ := json.Marshal(rep)
	if err := do(ctx, hc, "POST", cfg.ServerURL+"/api/v1/me/hardware", acct.Token, api.HardwareUpload{NodeID: node.NodeID, Report: raw}, nil); err != nil {
		return "Could not send results: " + err.Error()
	}
	return ""
}

func (a *App) checkHardware(w http.ResponseWriter, r *http.Request) {
	if !a.setBusy(true) {
		writeErr(w, 409, "a check is already running")
		return
	}
	defer a.setBusy(false)
	rep, err := hwcheck.Collect(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if old := loadReport(); old != nil && old.Network != nil {
		rep.Network = old.Network // keep the last speed test
	}
	saveReport(rep)
	rt := hwcheck.Rate(rep)
	note := uploadReport(r.Context(), rep)
	writeJSON(w, 200, map[string]any{"report": rep, "rating": rt, "note": note})
}

func (a *App) checkNetwork(w http.ResponseWriter, r *http.Request) {
	if !a.setBusy(true) {
		writeErr(w, 409, "a check is already running")
		return
	}
	defer a.setBusy(false)
	rep := loadReport()
	if rep == nil {
		var err error
		if rep, err = hwcheck.Collect(r.Context()); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	targets := []netcheck.Target{netcheck.Cloudflare()}
	var srv *netcheck.Target
	if cfg, hc, err := a.client(30 * time.Second); err == nil {
		t := netcheck.ControlServer(cfg.ServerURL, hc)
		srv = &t
		targets = append(targets, t) // fallback when Cloudflare is unreachable
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	rep.Network = netcheck.Measure(ctx, targets, srv)
	saveReport(rep)
	rt := hwcheck.Rate(rep)
	note := uploadReport(r.Context(), rep)
	writeJSON(w, 200, map[string]any{"report": rep, "rating": rt, "note": note})
}

// ---- agent process ----

func agentPath() string {
	name := "gpubhara-agent"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(hostcfg.ExeDir(), name)
}

// StartAgent starts the background agent unless it is already running.
func StartAgent() error {
	if st, err := hostcfg.LoadAgentStatus(); err == nil && procutil.Alive(st.PID) && time.Since(st.UpdatedAt) < 2*time.Minute {
		return nil
	}
	p := agentPath()
	if _, err := os.Stat(p); err != nil {
		return fmt.Errorf("the agent program (%s) is missing; unzip all the files into one folder", filepath.Base(p))
	}
	cmd := exec.Command(p)
	procutil.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *App) agentStart(w http.ResponseWriter, r *http.Request) {
	if err := StartAgent(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) autostartSet(w http.ResponseWriter, r *http.Request) {
	var req struct{ On bool }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	if err := setAutostart(req.On); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// logs returns the last lines of the agent log, for support.
func (a *App) logs(w http.ResponseWriter, r *http.Request) {
	f, err := os.Open(hostcfg.Path("logs/agent.log"))
	if err != nil {
		writeJSON(w, 200, map[string]any{"lines": []string{}})
		return
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > 200 {
			lines = lines[len(lines)-200:]
		}
	}
	writeJSON(w, 200, map[string]any{"lines": lines})
}

// OpenWindow shows the app. On Windows it uses Edge's app mode, falling back
// to the default browser.
func OpenWindow(url string) {
	switch runtime.GOOS {
	case "windows":
		for _, p := range []string{
			filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		} {
			if _, err := os.Stat(p); err == nil {
				if exec.Command(p, "--app="+url, "--window-size=1120,820").Start() == nil {
					return
				}
			}
		}
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}
