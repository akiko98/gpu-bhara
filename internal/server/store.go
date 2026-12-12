package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/akiko98/gpu-bhara/internal/api"
)

// The control server keeps its state in one JSON file. DEFAULT for the first
// test with a handful of hosts; move to PostgreSQL before opening sign-ups.

type Account struct {
	ID          string            `json:"id"`
	Phone       string            `json:"phone"`
	Name        string            `json:"name"`
	District    string            `json:"district"`
	CreatedAt   time.Time         `json:"created_at"`
	TokenHashes []string          `json:"token_hashes"`
	Payout      *api.PayoutMethod `json:"payout,omitempty"`
	TermsAt     time.Time         `json:"terms_accepted_at"`
}

type Node struct {
	ID            string          `json:"id"`
	AccountID     string          `json:"account_id"`
	Hostname      string          `json:"hostname"`
	CreatedAt     time.Time       `json:"created_at"`
	CertSerials   []string        `json:"cert_serials"` // accepted serials (current + previous)
	CertExpires   time.Time       `json:"cert_expires"`
	DesiredState  string          `json:"desired_state"`
	LastHeartbeat *time.Time      `json:"last_heartbeat,omitempty"`
	LastBeat      *api.Heartbeat  `json:"last_beat,omitempty"`
	LastIP        string          `json:"last_ip,omitempty"`
	Hardware      json.RawMessage `json:"hardware,omitempty"`
	HardwareAt    *time.Time      `json:"hardware_at,omitempty"`
	Tier          string          `json:"tier,omitempty"`
	Eligible      bool            `json:"eligible"`
}

type state struct {
	AdminTokenHash string              `json:"admin_token_hash"`
	Accounts       map[string]*Account `json:"accounts"`
	Nodes          map[string]*Node    `json:"nodes"`
	Ledger         []api.LedgerEntry   `json:"ledger"`
}

type Store struct {
	mu   sync.Mutex
	path string
	s    state
}

func OpenStore(dir string) (*Store, error) {
	st := &Store{path: filepath.Join(dir, "state.json")}
	st.s.Accounts = map[string]*Account{}
	st.s.Nodes = map[string]*Node{}
	b, err := os.ReadFile(st.path)
	if err == nil {
		if err := json.Unmarshal(b, &st.s); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if st.s.Accounts == nil {
		st.s.Accounts = map[string]*Account{}
	}
	if st.s.Nodes == nil {
		st.s.Nodes = map[string]*Node{}
	}
	return st, nil
}

// saveLocked writes the state atomically. Caller holds mu.
func (st *Store) saveLocked() error {
	b, err := json.MarshalIndent(&st.s, "", "  ")
	if err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

// Update runs f with the lock held and saves afterwards.
func (st *Store) Update(f func(s *state) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := f(&st.s); err != nil {
		return err
	}
	return st.saveLocked()
}

// View runs f with the lock held, without saving.
func (st *Store) View(f func(s *state)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	f(&st.s)
}

func randomToken(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func newID(prefix string) string { return prefix + "_" + randomToken(8) }

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (s *state) accountByToken(token string) *Account {
	if token == "" {
		return nil
	}
	h := hashToken(token)
	for _, a := range s.Accounts {
		for _, th := range a.TokenHashes {
			if th == h {
				return a
			}
		}
	}
	return nil
}

func (s *state) accountByPhone(phone string) *Account {
	for _, a := range s.Accounts {
		if a.Phone == phone {
			return a
		}
	}
	return nil
}
