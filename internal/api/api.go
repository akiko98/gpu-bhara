// Package api holds the JSON types shared by the host app, the agent and the
// control server. Keep it free of logic so all three can import it.
package api

import (
	"encoding/json"
	"time"
)

// Version of the wire protocol. Bump when a breaking change is made.
const ProtocolVersion = 1

// ---- Sign-up (host app <-> control server, HTTPS, server CA pinned) ----

type OTPRequest struct {
	Phone string `json:"phone"` // Bangladeshi mobile, normalised to +8801XXXXXXXXX
}

type OTPRequestResponse struct {
	SentTo string `json:"sent_to"`
	// DevCode is only filled when the server runs with -dev-otp, because no
	// SMS gateway is connected yet (STUB). The app shows it to the tester.
	DevCode   string    `json:"dev_code,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

type OTPVerify struct {
	Phone    string `json:"phone"`
	Code     string `json:"code"`
	Name     string `json:"name"`
	District string `json:"district"`
	// AcceptedTerms must be true: the host agrees to the acceptable-use rules.
	AcceptedTerms bool `json:"accepted_terms"`
}

type Session struct {
	AccountID string `json:"account_id"`
	Token     string `json:"token"` // bearer token for /api/v1
	Name      string `json:"name"`
	Phone     string `json:"phone"`
	District  string `json:"district"`
}

// ---- Node enrolment (agent -> control server) ----

type EnrollRequest struct {
	// NodeID is set when this PC enrolled before (for example after its
	// certificate expired while the PC was off), so it keeps its identity.
	NodeID       string `json:"node_id,omitempty"`
	CSRPEM       string `json:"csr_pem"`
	Hostname     string `json:"hostname"`
	AgentVersion string `json:"agent_version"`
}

type EnrollResponse struct {
	NodeID  string    `json:"node_id"`
	CertPEM string    `json:"cert_pem"`
	Expires time.Time `json:"expires"`
}

// ---- Heartbeat (agent -> control server, mutual TLS) ----

type GPUTelemetry struct {
	Name        string  `json:"name"`
	TempC       float64 `json:"temp_c,omitempty"`
	UtilPercent float64 `json:"util_percent,omitempty"`
	MemUsedMB   float64 `json:"mem_used_mb,omitempty"`
	MemTotalMB  float64 `json:"mem_total_mb,omitempty"`
	PowerW      float64 `json:"power_w,omitempty"`
	Source      string  `json:"source"` // "nvidia-smi" or "none"
}

type Heartbeat struct {
	NodeID        string         `json:"node_id"`
	AgentVersion  string         `json:"agent_version"`
	State         string         `json:"state"` // see NodeState*
	UptimeSec     int64          `json:"uptime_sec"`
	GPUs          []GPUTelemetry `json:"gpus"`
	OnBattery     *bool          `json:"on_battery,omitempty"` // nil = unknown
	BatteryPct    *int           `json:"battery_pct,omitempty"`
	CPUPercent    float64        `json:"cpu_percent,omitempty"`
	LastError     string         `json:"last_error,omitempty"`
	SentAt        time.Time      `json:"sent_at"`
	RentModeReady bool           `json:"rent_mode_ready"` // false until rent mode is built
}

type HeartbeatResponse struct {
	// DesiredState is what the host asked for in the app: NodeStateIdle or
	// NodeStateAvailable.
	DesiredState    string    `json:"desired_state"`
	NextIntervalSec int       `json:"next_interval_sec"`
	ServerTime      time.Time `json:"server_time"`
	Message         string    `json:"message,omitempty"`
}

const (
	NodeStateIdle      = "idle"      // connected, not offered for rent
	NodeStateAvailable = "available" // host pressed Start renting
	NodeStateBusy      = "busy"      // a renter session is running (not reachable yet)
	NodeStateOffline   = "offline"   // server-side only: no heartbeat recently
)

type RenewRequest struct {
	CSRPEM string `json:"csr_pem"`
}

// ---- Host dashboard (host app <-> control server) ----

type HardwareUpload struct {
	NodeID string          `json:"node_id,omitempty"`
	Report json.RawMessage `json:"report"` // a hwcheck.Report
}

type RentingRequest struct {
	On bool `json:"on"`
}

type NodeSummary struct {
	NodeID        string     `json:"node_id"`
	Hostname      string     `json:"hostname"`
	State         string     `json:"state"`
	DesiredState  string     `json:"desired_state"`
	LastHeartbeat *time.Time `json:"last_heartbeat,omitempty"`
	AgentVersion  string     `json:"agent_version"`
	Tier          string     `json:"tier,omitempty"`
}

type LedgerEntry struct {
	ID         string    `json:"id"`
	NodeID     string    `json:"node_id"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"` // "session", "test_credit", "payout"
	Minutes    int       `json:"minutes,omitempty"`
	AmountBDT  float64   `json:"amount_bdt"` // host's share, after platform fee
	Note       string    `json:"note,omitempty"`
	ReleasesAt time.Time `json:"releases_at"` // after the payout hold
}

type Earnings struct {
	TodayBDT     float64       `json:"today_bdt"`
	WeekBDT      float64       `json:"week_bdt"`
	PendingBDT   float64       `json:"pending_bdt"`   // inside the hold period
	AvailableBDT float64       `json:"available_bdt"` // past the hold, not paid yet
	PaidBDT      float64       `json:"paid_bdt"`
	HoldDays     int           `json:"hold_days"`
	PlatformFee  float64       `json:"platform_fee"` // 0.20 = 20 %
	Entries      []LedgerEntry `json:"entries"`
	Payout       *PayoutMethod `json:"payout,omitempty"`
	PayoutsLive  bool          `json:"payouts_live"` // false: payouts are a stub
}

type PayoutMethod struct {
	Kind    string `json:"kind"`    // "bkash", "nagad", "bank"
	Account string `json:"account"` // wallet number or bank account
	Name    string `json:"name"`    // account holder's name
}

type Dashboard struct {
	Session  Session       `json:"session"`
	Nodes    []NodeSummary `json:"nodes"`
	Earnings Earnings      `json:"earnings"`
}
