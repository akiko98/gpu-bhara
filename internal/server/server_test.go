package server

import (
	"archive/zip"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/akiko98/gpu-bhara/internal/api"
	"github.com/akiko98/gpu-bhara/internal/pki"
)

func TestNormalisePhone(t *testing.T) {
	for in, want := range map[string]string{"01712345678": "+8801712345678", "+880 1712-345678": "+8801712345678", "8801912345678": "+8801912345678"} {
		if got, err := NormalisePhone(in); err != nil || got != want {
			t.Errorf("%q: got %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"0171234567", "01212345678", "+9101712345678", "abc"} {
		if _, err := NormalisePhone(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

// TestSignupEnrolHeartbeat runs the whole host flow against a real TLS server.
func TestSignupEnrolHeartbeat(t *testing.T) {
	dir := t.TempDir()
	ca, err := pki.LoadOrCreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := OpenStore(dir)
	s := New(ca, st, Options{DevOTP: true})
	ts := httptest.NewUnstartedServer(s.Handler())
	cert, _ := ca.ServerCert([]string{"127.0.0.1"})
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientCAs: pool, ClientAuth: tls.VerifyClientCertIfGiven}
	ts.StartTLS()
	defer ts.Close()

	client := func(c *tls.Certificate) *http.Client {
		tc := &tls.Config{RootCAs: pool}
		if c != nil {
			tc.Certificates = []tls.Certificate{*c}
		}
		return &http.Client{Transport: &http.Transport{TLSClientConfig: tc}}
	}
	post := func(c *http.Client, path, token string, in, out any) int {
		b, _ := json.Marshal(in)
		req, _ := http.NewRequest("POST", ts.URL+path, bytes.NewReader(b))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if out != nil {
			_ = json.NewDecoder(resp.Body).Decode(out)
		}
		return resp.StatusCode
	}
	plain := client(nil)

	var otp api.OTPRequestResponse
	if code := post(plain, "/api/v1/auth/otp/request", "", api.OTPRequest{Phone: "01712345678"}, &otp); code != 200 || len(otp.DevCode) != 6 {
		t.Fatalf("otp request %d %+v", code, otp)
	}
	if code := post(plain, "/api/v1/auth/otp/verify", "", api.OTPVerify{Phone: "01712345678", Code: "000000x", Name: "Test", AcceptedTerms: true}, nil); code != 401 {
		t.Fatalf("wrong code accepted: %d", code)
	}
	var sess api.Session
	if code := post(plain, "/api/v1/auth/otp/verify", "", api.OTPVerify{Phone: "01712345678", Code: otp.DevCode, Name: "Test Host", AcceptedTerms: true}, &sess); code != 200 || sess.Token == "" {
		t.Fatalf("verify %d", code)
	}

	key, _ := pki.NewKey()
	csr, _ := pki.NewCSR(key, "pc1")
	var en api.EnrollResponse
	if code := post(plain, "/api/v1/nodes/enroll", "", api.EnrollRequest{CSRPEM: string(csr)}, nil); code != 401 {
		t.Fatalf("enrol without token: %d", code)
	}
	if code := post(plain, "/api/v1/nodes/enroll", sess.Token, api.EnrollRequest{CSRPEM: string(csr), Hostname: "pc1"}, &en); code != 200 || en.NodeID == "" {
		t.Fatalf("enrol %d", code)
	}
	kp, _ := pki.KeyPEM(key)
	nodeCert, err := tls.X509KeyPair([]byte(en.CertPEM), kp)
	if err != nil {
		t.Fatal(err)
	}
	mtls := client(&nodeCert)

	if code := post(plain, "/agent/v1/heartbeat", "", api.Heartbeat{}, nil); code != 401 {
		t.Fatalf("heartbeat without cert: %d", code)
	}
	var hb api.HeartbeatResponse
	if code := post(mtls, "/agent/v1/heartbeat", "", api.Heartbeat{State: api.NodeStateIdle}, &hb); code != 200 || hb.DesiredState != api.NodeStateIdle {
		t.Fatalf("heartbeat %d %+v", code, hb)
	}
	if code := post(plain, "/api/v1/me/renting", sess.Token, api.RentingRequest{On: true}, nil); code != 200 {
		t.Fatalf("renting %d", code)
	}
	post(mtls, "/agent/v1/heartbeat", "", api.Heartbeat{State: api.NodeStateIdle}, &hb)
	if hb.DesiredState != api.NodeStateAvailable || hb.Message == "" {
		t.Fatalf("want available with not-eligible message, got %+v", hb)
	}

	// Re-enrolling the same node revokes the old certificate.
	csr2, _ := pki.NewCSR(key, "pc1")
	var en2 api.EnrollResponse
	post(plain, "/api/v1/nodes/enroll", sess.Token, api.EnrollRequest{NodeID: en.NodeID, CSRPEM: string(csr2)}, &en2)
	if en2.NodeID != en.NodeID {
		t.Fatalf("node id changed: %s -> %s", en.NodeID, en2.NodeID)
	}
	mtls.CloseIdleConnections()
	if code := post(client(&nodeCert), "/agent/v1/heartbeat", "", api.Heartbeat{}, nil); code != 403 {
		t.Fatalf("old cert still accepted: %d", code)
	}
}

func TestBuildHostPackage(t *testing.T) {
	src := filepath.Join(t.TempDir(), "in.zip")
	f, _ := os.Create(src)
	zw := zip.NewWriter(f)
	zw.Create("GPUBhara-Host-0.1.0/")
	w, _ := zw.Create("GPUBhara-Host-0.1.0/GPU Bhara Host.exe")
	w.Write([]byte("exe"))
	zw.Close()
	f.Close()

	var out bytes.Buffer
	if err := BuildHostPackage(src, []byte(`{"server_url":"https://x:1"}`), &out); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	want := "GPUBhara-Host-0.1.0/host-config.json"
	if len(names) != 3 || names[2] != want {
		t.Fatalf("got %v", names)
	}
}
