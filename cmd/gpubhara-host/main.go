// gpubhara-host is the host's companion app (GPU Bhara Host.exe): sign-up,
// hardware check, earnings and the Start renting button. It opens its screens
// in an Edge app window and starts the background agent.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/akiko98/gpu-bhara/internal/hostcfg"
	"github.com/akiko98/gpu-bhara/internal/hostui"
	"github.com/akiko98/gpu-bhara/internal/procutil"
)

var version = "0.1.0-dev"

func main() {
	noOpen := flag.Bool("no-open", false, "do not open a window; print the address instead (for testing)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if err := hostcfg.EnsureDir(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if lf, err := os.OpenFile(hostcfg.Path("logs/app.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(io.MultiWriter(lf, os.Stderr))
	}

	// A second launch just brings the existing window back.
	if ok, _ := procutil.SingleInstance("GPUBharaHostApp"); !ok {
		if u := hostui.ExistingURL(); u != "" {
			hostui.OpenWindow(u)
		}
		return
	}

	app := hostui.New(version)
	ln, err := app.Listen()
	if err != nil {
		log.Fatal(err)
	}
	app.SaveUIInfo()
	srv := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	// If the host already signed in, make sure the agent is running.
	if _, err := hostcfg.LoadAccount(); err == nil {
		if err := hostui.StartAgent(); err != nil {
			log.Printf("start agent: %v", err)
		}
	}

	log.Printf("GPU Bhara Host %s at %s", version, app.URL())
	if *noOpen {
		fmt.Println(app.URL())
	} else {
		hostui.OpenWindow(app.URL())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	app.WaitIdle(ctx)
	_ = srv.Close()
}
