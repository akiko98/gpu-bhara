// Package hostcfg is the on-disk state shared by the host app and the agent:
// the server address, the signed-in account, the node identity and the
// agent's last status. Everything lives in one per-user folder:
//
//	Windows: %LOCALAPPDATA%\GPUBhara
//	Linux:   ~/.cache/gpubhara (only for development)
package hostcfg

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/akiko98/gpu-bhara/internal/api"
	"github.com/akiko98/gpu-bhara/internal/pki"
)

// ConfigFileName is the file the person who shares the app puts next to the
// .exe files. It says which control server to use and pins its CA.
const ConfigFileName = "host-config.json"

type Config struct {
	ServerURL   string `json:"server_url"`    // e.g. https://203.0.113.10:8443
	ServerCAPEM string `json:"server_ca_pem"` // the control server's CA, pinned
}

type Account struct {
	api.Session
	SavedAt time.Time `json:"saved_at"`
}

type Node struct {
	NodeID  string    `json:"node_id"`
	Expires time.Time `json:"expires"`
}

// AgentStatus is written by the agent every heartbeat and read by the app.
type AgentStatus struct {
	PID           int       `json:"pid"`
	Version       string    `json:"version"`
	NodeID        string    `json:"node_id"`
	State         string    `json:"state"`
	DesiredState  string    `json:"desired_state"`
	Connected     bool      `json:"connected"`
	LastOK        time.Time `json:"last_ok"`
	LastError     string    `json:"last_error,omitempty"`
	CertExpires   time.Time `json:"cert_expires"`
	UpdatedAt     time.Time `json:"updated_at"`
	ServerMessage string    `json:"server_message,omitempty"`
	RentModeNote  string    `json:"rent_mode_note,omitempty"`
}

func Dir() string {
	if d := os.Getenv("GPUBHARA_HOME"); d != "" {
		return d
	}
	base, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		base = os.TempDir()
	}
	name := "gpubhara"
	if runtime.GOOS == "windows" {
		name = "GPUBhara"
	}
	return filepath.Join(base, name)
}

func Path(name string) string { return filepath.Join(Dir(), name) }

func EnsureDir() error { return os.MkdirAll(filepath.Join(Dir(), "logs"), 0o700) }

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// WriteJSON writes atomically, so the app never reads half a file.
func WriteJSON(name string, v any) error {
	if err := EnsureDir(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := Path(name + ".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, Path(name))
}

// ExeDir is the folder of the running program.
func ExeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// LoadConfig reads host-config.json from the data folder, or failing that
// from next to the program (and copies it into the data folder).
func LoadConfig() (*Config, error) {
	var c Config
	if err := readJSON(Path(ConfigFileName), &c); err == nil && c.ServerURL != "" {
		return &c, nil
	}
	if err := readJSON(filepath.Join(ExeDir(), ConfigFileName), &c); err == nil && c.ServerURL != "" {
		_ = WriteJSON(ConfigFileName, c)
		return &c, nil
	}
	return nil, fmt.Errorf("%s not found next to the app or in %s", ConfigFileName, Dir())
}

func SaveConfig(c *Config) error {
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
	if !strings.HasPrefix(c.ServerURL, "https://") {
		return errors.New("server address must start with https://")
	}
	if _, err := pki.Pool([]byte(c.ServerCAPEM)); err != nil {
		return err
	}
	return WriteJSON(ConfigFileName, c)
}

func LoadAccount() (*Account, error) {
	var a Account
	if err := readJSON(Path("account.json"), &a); err != nil {
		return nil, err
	}
	if a.Token == "" {
		return nil, errors.New("not signed in")
	}
	return &a, nil
}

func SaveAccount(s api.Session) error {
	return WriteJSON("account.json", Account{Session: s, SavedAt: time.Now()})
}

// SignOut forgets the account and the node identity on this PC.
func SignOut() {
	for _, f := range []string{"account.json", "node.json", "node.key", "node.crt"} {
		_ = os.Remove(Path(f))
	}
}

func LoadNode() (*Node, error) {
	var n Node
	if err := readJSON(Path("node.json"), &n); err != nil {
		return nil, err
	}
	return &n, nil
}

func LoadAgentStatus() (*AgentStatus, error) {
	var s AgentStatus
	if err := readJSON(Path("agent-status.json"), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// HTTPClient talks to the control server, trusting only its pinned CA. With
// clientCert set, it also presents the node certificate (mutual TLS).
func (c *Config) HTTPClient(clientCert *tls.Certificate, timeout time.Duration) (*http.Client, error) {
	pool, err := pki.Pool([]byte(c.ServerCAPEM))
	if err != nil {
		return nil, err
	}
	tc := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}
	if clientCert != nil {
		tc.Certificates = []tls.Certificate{*clientCert}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tc
	return &http.Client{Transport: tr, Timeout: timeout}, nil
}
