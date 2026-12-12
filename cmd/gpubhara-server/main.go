// gpubhara-server is the first, minimal control server for testing the host
// app. Run it on any machine the host's PC can reach on one TCP port.
//
//	gpubhara-server -public-host 203.0.113.10 -dev-otp
//
// On first start it creates a private CA in the data folder, prints an admin
// token, and writes host-config.json, which goes next to the host app.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/akiko98/gpu-bhara/internal/hostcfg"
	"github.com/akiko98/gpu-bhara/internal/pki"
	"github.com/akiko98/gpu-bhara/internal/server"
)

var version = "0.1.0-dev"

func main() {
	addr := flag.String("addr", ":8443", "address to listen on")
	dataDir := flag.String("data", "./server-data", "folder for the CA, state and host-config.json")
	hosts := flag.String("public-host", "", "comma-separated IP addresses or DNS names hosts use to reach this server (required)")
	devOTP := flag.Bool("dev-otp", false, "TEST ONLY: show sign-up codes in the app and on the admin page instead of sending SMS (no SMS gateway yet)")
	publicPort := flag.String("public-port", "", "port hosts connect to, when it differs from -addr (for example behind a tunnel)")
	hostZip := flag.String("host-zip", "", "the Windows host app zip (without settings) to offer on the admin page; default: GPUBhara-Host.zip in the data folder")
	resetAdmin := flag.Bool("reset-admin-token", false, "print a new admin token and exit")
	flag.Parse()

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	ca, err := pki.LoadOrCreateCA(*dataDir)
	if err != nil {
		log.Fatalf("CA: %v", err)
	}
	st, err := server.OpenStore(*dataDir)
	if err != nil {
		log.Fatalf("state: %v", err)
	}
	if *hostZip == "" {
		*hostZip = filepath.Join(*dataDir, "GPUBhara-Host.zip")
	}
	srv := server.New(ca, st, server.Options{DevOTP: *devOTP, HostZipPath: *hostZip})

	if *resetAdmin {
		tok, err := srv.ResetAdminToken()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println("New admin token:", tok)
		return
	}
	if *hosts == "" {
		log.Fatal("-public-host is required: the IP address or name that the host PC will use to reach this server, e.g. -public-host 203.0.113.10")
	}
	var hostList []string
	for _, h := range strings.Split(*hosts, ",") {
		if h = strings.TrimSpace(h); h != "" {
			hostList = append(hostList, h)
		}
	}
	hostList = append(hostList, "localhost", "127.0.0.1")

	if tok, err := srv.EnsureAdminToken(); err != nil {
		log.Fatal(err)
	} else if tok != "" {
		fmt.Printf("\n  Admin token (shown once, keep it): %s\n\n", tok)
	}

	cert, err := ca.ServerCert(hostList)
	if err != nil {
		log.Fatal(err)
	}
	port := (*addr)[strings.LastIndex(*addr, ":")+1:]
	if *publicPort != "" {
		port = *publicPort
	}
	cfg := hostcfg.Config{ServerURL: fmt.Sprintf("https://%s:%s", hostURLPart(hostList[0]), port), ServerCAPEM: string(ca.CertPEM)}
	cfgPath := filepath.Join(*dataDir, hostcfg.ConfigFileName)
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(cfgPath, b, 0o644); err != nil {
		log.Fatal(err)
	}
	srv.Opts.HostConfigJSON = b

	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	hs := &http.Server{
		Addr:    *addr,
		Handler: logRequests(srv.Handler()),
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{cert},
			ClientCAs:    pool,
			// Node certificates are checked when presented; agent routes
			// refuse requests without one.
			ClientAuth: tls.VerifyClientCertIfGiven,
		},
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Printf("GPU Bhara control server %s", version)
	log.Printf("CA fingerprint (SHA-256): %s", pki.Fingerprint(ca.Cert))
	log.Printf("Host config for the app: %s (server_url %s)", cfgPath, cfg.ServerURL)
	log.Printf("Admin page: %s/admin", cfg.ServerURL)
	if *devOTP {
		log.Printf("WARNING: -dev-otp is on: sign-up codes are shown in the app. Test use only.")
	}
	log.Printf("Listening on %s", *addr)
	log.Fatal(hs.ListenAndServeTLS("", ""))
}

func hostURLPart(h string) string {
	if strings.Contains(h, ":") { // IPv6
		return "[" + h + "]"
	}
	return h
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		if !strings.HasPrefix(r.URL.Path, "/agent/v1/heartbeat") && !strings.HasPrefix(r.URL.Path, "/api/v1/speed") && !strings.HasPrefix(r.URL.Path, "/api/admin") {
			log.Printf("%s %s %s %s", r.RemoteAddr, r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
		}
	})
}
