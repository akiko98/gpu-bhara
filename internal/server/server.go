// Package server is the first, minimal control server: host sign-up with a
// phone OTP, node enrolment with client certificates, heartbeats over mutual
// TLS, a hardware-report store, an earnings ledger and a small admin page.
//
// It is enough to test the host app with real hosts. Matching renters,
// sessions, renter billing and payouts are not here yet.
package server

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/akiko98/gpu-bhara/internal/api"
	"github.com/akiko98/gpu-bhara/internal/hwcheck"
	"github.com/akiko98/gpu-bhara/internal/pki"
	"github.com/akiko98/gpu-bhara/internal/stubs/payments"
)

const (
	HeartbeatInterval = 10 * time.Second
	OfflineAfter      = 35 * time.Second
	otpTTL            = 5 * time.Minute
	otpMaxTries       = 5
)

type Options struct {
	// DevOTP returns the OTP to the app instead of sending an SMS. STUB until
	// an SMS gateway (for example a local bulk-SMS provider) is connected.
	DevOTP bool
	// HostZipPath is the Windows host app zip without settings. The admin
	// page offers it with this server's host-config.json added.
	HostZipPath    string
	HostConfigJSON []byte
}

type Server struct {
	CA    *pki.CA
	Store *Store
	Opts  Options

	mu      sync.Mutex
	otps    map[string]*otp // by phone
	limiter map[string][]time.Time
}

type otp struct {
	codeHash string
	expires  time.Time
	tries    int
	sentAt   time.Time
	devCode  string // kept only so the admin page can show it in dev mode
}

func New(ca *pki.CA, st *Store, o Options) *Server {
	return &Server{CA: ca, Store: st, Opts: o, otps: map[string]*otp{}, limiter: map[string][]time.Time{}}
}

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/v1/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "time": time.Now(), "protocol": api.ProtocolVersion})
	})
	m.HandleFunc("GET /api/v1/speed/down", s.speedDown)
	m.HandleFunc("POST /api/v1/speed/up", s.speedUp)
	m.HandleFunc("POST /api/v1/auth/otp/request", s.otpRequest)
	m.HandleFunc("POST /api/v1/auth/otp/verify", s.otpVerify)
	m.HandleFunc("GET /api/v1/me/dashboard", s.withAccount(s.dashboard))
	m.HandleFunc("POST /api/v1/me/hardware", s.withAccount(s.hardware))
	m.HandleFunc("POST /api/v1/me/renting", s.withAccount(s.renting))
	m.HandleFunc("PUT /api/v1/me/payout", s.withAccount(s.payout))
	m.HandleFunc("POST /api/v1/me/signout", s.withAccount(s.signout))
	m.HandleFunc("POST /api/v1/nodes/enroll", s.withAccount(s.enroll))
	m.HandleFunc("POST /agent/v1/heartbeat", s.withNode(s.heartbeat))
	m.HandleFunc("POST /agent/v1/renew", s.withNode(s.renew))
	m.HandleFunc("GET /admin", s.adminPage)
	m.HandleFunc("GET /api/admin/overview", s.withAdmin(s.adminOverview))
	m.HandleFunc("POST /api/admin/test-credit", s.withAdmin(s.adminTestCredit))
	m.HandleFunc("GET /api/admin/host-package", s.withAdmin(s.adminHostPackage))
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "GPU Bhara control server. Admin page: /admin")
	})
	return securityHeaders(m)
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any, max int64) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, max))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// allow is a simple sliding-window limiter: at most n events per window.
func (s *Server) allow(key string, n int, window time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var keep []time.Time
	for _, t := range s.limiter[key] {
		if now.Sub(t) < window {
			keep = append(keep, t)
		}
	}
	if len(keep) >= n {
		s.limiter[key] = keep
		return false
	}
	s.limiter[key] = append(keep, now)
	return true
}

var bdPhone = regexp.MustCompile(`^01[3-9][0-9]{8}$`)

// NormalisePhone accepts 01XXXXXXXXX, 8801XXXXXXXXX or +8801XXXXXXXXX and
// returns +8801XXXXXXXXX.
func NormalisePhone(p string) (string, error) {
	p = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(p))
	p = strings.TrimPrefix(p, "+")
	p = strings.TrimPrefix(p, "88")
	if !bdPhone.MatchString(p) {
		return "", errors.New("enter a Bangladeshi mobile number, like 01712345678")
	}
	return "+88" + p, nil
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	t, ok := strings.CutPrefix(h, "Bearer ")
	if !ok {
		return ""
	}
	return strings.TrimSpace(t)
}

type accountHandler func(w http.ResponseWriter, r *http.Request, a *Account)

func (s *Server) withAccount(h accountHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var acct *Account
		s.Store.View(func(st *state) {
			if a := st.accountByToken(bearer(r)); a != nil {
				cp := *a
				acct = &cp
			}
		})
		if acct == nil {
			writeErr(w, 401, "not signed in")
			return
		}
		h(w, r, acct)
	}
}

type nodeHandler func(w http.ResponseWriter, r *http.Request, nodeID string, cert *x509.Certificate)

// withNode accepts only requests that presented a node certificate signed by
// our CA (verified by the TLS layer) whose serial is still current.
func (s *Server) withNode(h nodeHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
			writeErr(w, 401, "node certificate required")
			return
		}
		leaf := r.TLS.VerifiedChains[0][0]
		if len(leaf.Subject.OrganizationalUnit) == 0 || leaf.Subject.OrganizationalUnit[0] != "node" {
			writeErr(w, 403, "not a node certificate")
			return
		}
		nodeID := leaf.Subject.CommonName
		serial := leaf.SerialNumber.Text(16)
		ok := false
		s.Store.View(func(st *state) {
			if n := st.Nodes[nodeID]; n != nil {
				for _, sn := range n.CertSerials {
					if sn == serial {
						ok = true
					}
				}
				if _, acctOK := st.Accounts[n.AccountID]; !acctOK {
					ok = false
				}
			}
		})
		if !ok {
			writeErr(w, 403, "node certificate revoked or unknown; sign in again in the app")
			return
		}
		h(w, r, nodeID, leaf)
	}
}

func (s *Server) adminOK(r *http.Request) bool {
	t := bearer(r)
	var h string
	s.Store.View(func(st *state) { h = st.AdminTokenHash })
	return t != "" && h != "" && subtle.ConstantTimeCompare([]byte(hashToken(t)), []byte(h)) == 1
}

func (s *Server) withAdmin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.adminOK(r) {
			writeErr(w, 401, "admin token required")
			return
		}
		h(w, r)
	}
}

// ---- speed test ----

const maxSpeedBytes = 50_000_000

func (s *Server) speedDown(w http.ResponseWriter, r *http.Request) {
	if !s.allow("speed:"+clientIP(r), 1200, time.Minute) {
		writeErr(w, 429, "too many requests")
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
	if n < 0 || n > maxSpeedBytes {
		n = maxSpeedBytes
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(n))
	buf := make([]byte, 64<<10)
	for n > 0 {
		k := min(n, len(buf))
		if _, err := w.Write(buf[:k]); err != nil {
			return
		}
		n -= k
	}
}

func (s *Server) speedUp(w http.ResponseWriter, r *http.Request) {
	if !s.allow("speed:"+clientIP(r), 1200, time.Minute) {
		writeErr(w, 429, "too many requests")
		return
	}
	n, _ := io.Copy(io.Discard, io.LimitReader(r.Body, maxSpeedBytes))
	writeJSON(w, 200, map[string]int64{"bytes": n})
}

// ---- sign-up ----

func (s *Server) otpRequest(w http.ResponseWriter, r *http.Request) {
	var req api.OTPRequest
	if err := readJSON(r, &req, 4096); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	phone, err := NormalisePhone(req.Phone)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !s.allow("otp-ip:"+clientIP(r), 10, time.Hour) || !s.allow("otp-phone:"+phone, 5, time.Hour) {
		writeErr(w, 429, "too many codes requested; wait a while and try again")
		return
	}
	s.mu.Lock()
	if o := s.otps[phone]; o != nil && time.Since(o.sentAt) < 30*time.Second {
		s.mu.Unlock()
		writeErr(w, 429, "a code was just sent; wait 30 seconds")
		return
	}
	n, _ := randInt(1_000_000)
	code := fmt.Sprintf("%06d", n)
	o := &otp{codeHash: hashToken(phone + ":" + code), expires: time.Now().Add(otpTTL), sentAt: time.Now()}
	if s.Opts.DevOTP {
		o.devCode = code
	}
	s.otps[phone] = o
	s.mu.Unlock()

	resp := api.OTPRequestResponse{SentTo: phone, ExpiresAt: o.expires}
	if s.Opts.DevOTP {
		// STUB: no SMS gateway yet. The code goes back to the app and into the log.
		resp.DevCode = code
		log.Printf("[dev-otp] code for %s is %s", maskPhone(phone), code)
	} else {
		log.Printf("[otp] SMS sending is not connected (stub); start the server with -dev-otp for testing")
		writeErr(w, 503, "SMS sending is not set up on this server yet")
		return
	}
	writeJSON(w, 200, resp)
}

func maskPhone(p string) string {
	if len(p) < 6 {
		return p
	}
	return p[:6] + strings.Repeat("*", len(p)-9) + p[len(p)-3:]
}

func (s *Server) otpVerify(w http.ResponseWriter, r *http.Request) {
	var req api.OTPVerify
	if err := readJSON(r, &req, 4096); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	phone, err := NormalisePhone(req.Phone)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 2 || len(req.Name) > 80 {
		writeErr(w, 400, "enter your name")
		return
	}
	if !req.AcceptedTerms {
		writeErr(w, 400, "you need to accept the host rules to continue")
		return
	}
	s.mu.Lock()
	o := s.otps[phone]
	valid := false
	if o != nil && time.Now().Before(o.expires) && o.tries < otpMaxTries {
		o.tries++
		valid = subtle.ConstantTimeCompare([]byte(o.codeHash), []byte(hashToken(phone+":"+strings.TrimSpace(req.Code)))) == 1
		if valid {
			delete(s.otps, phone)
		}
	}
	s.mu.Unlock()
	if !valid {
		writeErr(w, 401, "wrong or expired code")
		return
	}
	token := randomToken(32)
	var sess api.Session
	err = s.Store.Update(func(st *state) error {
		a := st.accountByPhone(phone)
		if a == nil {
			a = &Account{ID: newID("acct"), Phone: phone, CreatedAt: time.Now()}
			st.Accounts[a.ID] = a
		}
		a.Name = req.Name
		a.District = strings.TrimSpace(req.District)
		a.TermsAt = time.Now()
		a.TokenHashes = append(a.TokenHashes, hashToken(token))
		if len(a.TokenHashes) > 5 { // keep the 5 newest sign-ins
			a.TokenHashes = a.TokenHashes[len(a.TokenHashes)-5:]
		}
		sess = api.Session{AccountID: a.ID, Token: token, Name: a.Name, Phone: a.Phone, District: a.District}
		return nil
	})
	if err != nil {
		writeErr(w, 500, "could not save account")
		return
	}
	log.Printf("[signup] %s signed in as %s", maskPhone(phone), sess.AccountID)
	writeJSON(w, 200, sess)
}

func (s *Server) signout(w http.ResponseWriter, r *http.Request, a *Account) {
	h := hashToken(bearer(r))
	_ = s.Store.Update(func(st *state) error {
		acct := st.Accounts[a.ID]
		var keep []string
		for _, t := range acct.TokenHashes {
			if t != h {
				keep = append(keep, t)
			}
		}
		acct.TokenHashes = keep
		return nil
	})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- enrolment ----

func (s *Server) enroll(w http.ResponseWriter, r *http.Request, a *Account) {
	var req api.EnrollRequest
	if err := readJSON(r, &req, 16<<10); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	if !s.allow("enroll:"+a.ID, 20, time.Hour) {
		writeErr(w, 429, "too many enrolments")
		return
	}
	var nodeID string
	s.Store.View(func(st *state) {
		if n := st.Nodes[req.NodeID]; n != nil && n.AccountID == a.ID {
			nodeID = n.ID
		}
	})
	if nodeID == "" {
		nodeID = newID("node")
	}
	certPEM, exp, err := s.CA.SignNodeCSR([]byte(req.CSRPEM), nodeID)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	c, _ := pki.ParseCertPEM(certPEM)
	err = s.Store.Update(func(st *state) error {
		n := st.Nodes[nodeID]
		if n == nil {
			n = &Node{ID: nodeID, AccountID: a.ID, CreatedAt: time.Now(), DesiredState: api.NodeStateIdle}
			st.Nodes[nodeID] = n
		}
		n.Hostname = trimLen(req.Hostname, 64)
		n.CertSerials = []string{c.SerialNumber.Text(16)} // a fresh enrolment revokes older certs
		n.CertExpires = exp
		return nil
	})
	if err != nil {
		writeErr(w, 500, "could not save node")
		return
	}
	log.Printf("[enroll] %s enrolled %s (%s)", a.ID, nodeID, req.Hostname)
	writeJSON(w, 200, api.EnrollResponse{NodeID: nodeID, CertPEM: string(certPEM), Expires: exp})
}

func trimLen(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (s *Server) renew(w http.ResponseWriter, r *http.Request, nodeID string, cur *x509.Certificate) {
	var req api.RenewRequest
	if err := readJSON(r, &req, 16<<10); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	certPEM, exp, err := s.CA.SignNodeCSR([]byte(req.CSRPEM), nodeID)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	c, _ := pki.ParseCertPEM(certPEM)
	_ = s.Store.Update(func(st *state) error {
		n := st.Nodes[nodeID]
		n.CertSerials = []string{c.SerialNumber.Text(16), cur.SerialNumber.Text(16)}
		n.CertExpires = exp
		return nil
	})
	writeJSON(w, 200, api.EnrollResponse{NodeID: nodeID, CertPEM: string(certPEM), Expires: exp})
}

// ---- heartbeat ----

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request, nodeID string, _ *x509.Certificate) {
	var hb api.Heartbeat
	if err := readJSON(r, &hb, 64<<10); err != nil {
		writeErr(w, 400, "bad heartbeat")
		return
	}
	if !s.allow("hb:"+nodeID, 30, time.Minute) {
		writeErr(w, 429, "heartbeats too frequent")
		return
	}
	hb.NodeID = nodeID
	now := time.Now()
	var desired, msg string
	_ = s.Store.Update(func(st *state) error {
		n := st.Nodes[nodeID]
		n.LastHeartbeat = &now
		n.LastBeat = &hb
		n.LastIP = clientIP(r)
		desired = n.DesiredState
		if desired == api.NodeStateAvailable && !n.Eligible {
			msg = "This PC has not passed the hardware check yet, so it is not offered to renters."
		}
		return nil
	})
	if desired == "" {
		desired = api.NodeStateIdle
	}
	writeJSON(w, 200, api.HeartbeatResponse{DesiredState: desired, NextIntervalSec: int(HeartbeatInterval / time.Second), ServerTime: now, Message: msg})
}

// ---- host dashboard ----

func nodeState(n *Node, now time.Time) string {
	if n.LastHeartbeat == nil || now.Sub(*n.LastHeartbeat) > OfflineAfter {
		return api.NodeStateOffline
	}
	if n.LastBeat != nil && n.LastBeat.State != "" {
		return n.LastBeat.State
	}
	return api.NodeStateIdle
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, a *Account) {
	var d api.Dashboard
	now := time.Now()
	s.Store.View(func(st *state) {
		acct := st.Accounts[a.ID]
		d.Session = api.Session{AccountID: acct.ID, Name: acct.Name, Phone: acct.Phone, District: acct.District}
		for _, n := range st.Nodes {
			if n.AccountID != a.ID {
				continue
			}
			ns := api.NodeSummary{NodeID: n.ID, Hostname: n.Hostname, State: nodeState(n, now), DesiredState: n.DesiredState, LastHeartbeat: n.LastHeartbeat, Tier: n.Tier}
			if n.LastBeat != nil {
				ns.AgentVersion = n.LastBeat.AgentVersion
			}
			d.Nodes = append(d.Nodes, ns)
		}
		d.Earnings = earnings(st, a.ID, now)
		d.Earnings.Payout = acct.Payout
	})
	sort.Slice(d.Nodes, func(i, j int) bool { return d.Nodes[i].NodeID < d.Nodes[j].NodeID })
	writeJSON(w, 200, d)
}

func earnings(st *state, accountID string, now time.Time) api.Earnings {
	e := api.Earnings{HoldDays: payments.HoldDays, PlatformFee: hwcheck.Requirements.PlatformFee, PayoutsLive: payments.Live}
	y, m, dd := now.Date()
	today := time.Date(y, m, dd, 0, 0, 0, 0, now.Location())
	week := today.AddDate(0, 0, -6)
	for _, le := range st.Ledger {
		n := st.Nodes[le.NodeID]
		if n == nil || n.AccountID != accountID {
			continue
		}
		e.Entries = append(e.Entries, le)
		if le.Kind == "payout" {
			e.PaidBDT += -le.AmountBDT
			continue
		}
		if !le.At.Before(today) {
			e.TodayBDT += le.AmountBDT
		}
		if !le.At.Before(week) {
			e.WeekBDT += le.AmountBDT
		}
		if now.Before(le.ReleasesAt) {
			e.PendingBDT += le.AmountBDT
		} else {
			e.AvailableBDT += le.AmountBDT
		}
	}
	e.AvailableBDT -= e.PaidBDT
	sort.Slice(e.Entries, func(i, j int) bool { return e.Entries[i].At.After(e.Entries[j].At) })
	if len(e.Entries) > 50 {
		e.Entries = e.Entries[:50]
	}
	return e
}

func (s *Server) hardware(w http.ResponseWriter, r *http.Request, a *Account) {
	var up api.HardwareUpload
	if err := readJSON(r, &up, 256<<10); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	var rep hwcheck.Report
	if err := json.Unmarshal(up.Report, &rep); err != nil {
		writeErr(w, 400, "bad hardware report")
		return
	}
	// Rate on the server too, so the tier does not depend on the app.
	rt := hwcheck.Rate(&rep)
	now := time.Now()
	found := false
	_ = s.Store.Update(func(st *state) error {
		n := st.Nodes[up.NodeID]
		if n == nil || n.AccountID != a.ID {
			return nil
		}
		found = true
		n.Hardware, n.HardwareAt, n.Tier, n.Eligible = up.Report, &now, rt.Tier, rt.Eligible
		return nil
	})
	if !found {
		writeErr(w, 404, "this PC is not enrolled yet; wait for the agent to connect and try again")
		return
	}
	writeJSON(w, 200, rt)
}

func (s *Server) renting(w http.ResponseWriter, r *http.Request, a *Account) {
	var req api.RentingRequest
	if err := readJSON(r, &req, 1024); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	want := api.NodeStateIdle
	if req.On {
		want = api.NodeStateAvailable
	}
	_ = s.Store.Update(func(st *state) error {
		for _, n := range st.Nodes {
			if n.AccountID == a.ID {
				n.DesiredState = want
			}
		}
		return nil
	})
	log.Printf("[renting] %s set renting=%v", a.ID, req.On)
	writeJSON(w, 200, map[string]string{"desired_state": want})
}

func (s *Server) payout(w http.ResponseWriter, r *http.Request, a *Account) {
	var p api.PayoutMethod
	if err := readJSON(r, &p, 2048); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	p.Kind = strings.ToLower(strings.TrimSpace(p.Kind))
	if !payments.ValidKind(p.Kind) {
		writeErr(w, 400, "choose bKash, Nagad or bank")
		return
	}
	p.Account, p.Name = trimLen(p.Account, 40), trimLen(p.Name, 80)
	if p.Kind != "bank" {
		ph, err := NormalisePhone(p.Account)
		if err != nil {
			writeErr(w, 400, "enter the wallet's mobile number, like 01712345678")
			return
		}
		p.Account = ph
	} else if len(p.Account) < 6 {
		writeErr(w, 400, "enter the bank account number")
		return
	}
	_ = s.Store.Update(func(st *state) error { st.Accounts[a.ID].Payout = &p; return nil })
	writeJSON(w, 200, p)
}

// ---- admin ----

//go:embed admin.html
var adminHTML []byte

func (s *Server) adminPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'")
	_, _ = w.Write(adminHTML)
}

type adminNode struct {
	Node
	State   string `json:"state"`
	Account string `json:"account"`
	Phone   string `json:"phone"`
}

func (s *Server) adminOverview(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	out := map[string]any{}
	var nodes []adminNode
	var accounts []Account
	s.Store.View(func(st *state) {
		for _, a := range st.Accounts {
			cp := *a
			cp.TokenHashes = nil
			accounts = append(accounts, cp)
		}
		for _, n := range st.Nodes {
			an := adminNode{Node: *n, State: nodeState(n, now)}
			if a := st.Accounts[n.AccountID]; a != nil {
				an.Account, an.Phone = a.Name, a.Phone
			}
			an.CertSerials = nil
			nodes = append(nodes, an)
		}
		out["ledger_entries"] = len(st.Ledger)
	})
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].CreatedAt.Before(nodes[j].CreatedAt) })
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].CreatedAt.Before(accounts[j].CreatedAt) })
	out["nodes"], out["accounts"], out["server_time"], out["dev_otp"] = nodes, accounts, now, s.Opts.DevOTP
	_, zipErr := os.Stat(s.Opts.HostZipPath)
	out["host_package"] = zipErr == nil && len(s.Opts.HostConfigJSON) > 0
	if s.Opts.DevOTP {
		codes := map[string]string{}
		s.mu.Lock()
		for p, o := range s.otps {
			if now.Before(o.expires) {
				codes[p] = o.devCode
			}
		}
		s.mu.Unlock()
		out["pending_otps"] = codes
	}
	writeJSON(w, 200, out)
}

// adminTestCredit adds a pretend session to a node's earnings, so the host
// can see the earnings view working. Clearly labelled as test credit.
func (s *Server) adminTestCredit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeID  string `json:"node_id"`
		Minutes int    `json:"minutes"`
	}
	if err := readJSON(r, &req, 1024); err != nil || req.Minutes <= 0 || req.Minutes > 24*60 {
		writeErr(w, 400, "give node_id and minutes (1-1440)")
		return
	}
	var le api.LedgerEntry
	err := s.Store.Update(func(st *state) error {
		n := st.Nodes[req.NodeID]
		if n == nil {
			return errors.New("no such node")
		}
		tier := n.Tier
		price, ok := hwcheck.Requirements.PriceBDT[tier]
		if !ok {
			tier, price = "standard", hwcheck.Requirements.PriceBDT["standard"]
		}
		amt := float64(req.Minutes) / 60 * price * (1 - hwcheck.Requirements.PlatformFee)
		now := time.Now()
		le = api.LedgerEntry{ID: newID("le"), NodeID: n.ID, At: now, Kind: "test_credit", Minutes: req.Minutes,
			AmountBDT: float64(int(amt*100)) / 100, Note: fmt.Sprintf("Test credit (%s tier, no real renter)", tier),
			ReleasesAt: now.AddDate(0, 0, payments.HoldDays)}
		st.Ledger = append(st.Ledger, le)
		return nil
	})
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, le)
}

// EnsureAdminToken creates an admin token on first start and returns it (or
// "" if one already exists).
func (s *Server) EnsureAdminToken() (string, error) {
	var tok string
	err := s.Store.Update(func(st *state) error {
		if st.AdminTokenHash != "" {
			return nil
		}
		tok = randomToken(24)
		st.AdminTokenHash = hashToken(tok)
		return nil
	})
	return tok, err
}

// ResetAdminToken replaces the admin token.
func (s *Server) ResetAdminToken() (string, error) {
	tok := randomToken(24)
	err := s.Store.Update(func(st *state) error { st.AdminTokenHash = hashToken(tok); return nil })
	return tok, err
}

func randInt(n int64) (int64, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return 0, err
	}
	return v.Int64(), nil
}

// adminHostPackage serves the host app zip with this server's
// host-config.json added, ready to send to a host.
func (s *Server) adminHostPackage(w http.ResponseWriter, r *http.Request) {
	if len(s.Opts.HostConfigJSON) == 0 {
		writeErr(w, 404, "no host config yet")
		return
	}
	var buf bytes.Buffer
	if err := BuildHostPackage(s.Opts.HostZipPath, s.Opts.HostConfigJSON, &buf); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="GPUBhara-Host.zip"`)
	_, _ = w.Write(buf.Bytes())
}

// BuildHostPackage copies the zip at src and adds host-config.json inside its
// top folder (or at the root if it has none).
func BuildHostPackage(src string, config []byte, dst io.Writer) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return fmt.Errorf("host app zip not found at %s", src)
	}
	defer zr.Close()
	zw := zip.NewWriter(dst)
	prefix := ""
	for _, f := range zr.File {
		if path.Base(f.Name) == "host-config.json" {
			continue // replaced below
		}
		if prefix == "" && f.FileInfo().IsDir() && strings.Count(strings.TrimSuffix(f.Name, "/"), "/") == 0 {
			prefix = f.Name
		}
		if err := zw.Copy(f); err != nil {
			return err
		}
	}
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: prefix + "host-config.json", Method: zip.Deflate, Modified: time.Now()})
	if err != nil {
		return err
	}
	if _, err := fw.Write(config); err != nil {
		return err
	}
	return zw.Close()
}
