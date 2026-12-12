// gpubhara-agent is the host's background agent. The host app starts it; it
// has no window. It only makes outgoing connections to the control server.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/akiko98/gpu-bhara/internal/agent"
	"github.com/akiko98/gpu-bhara/internal/hostcfg"
	"github.com/akiko98/gpu-bhara/internal/procutil"
)

var version = "0.1.0-dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	toStderr := flag.Bool("stderr", false, "log to the terminal as well as the log file")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if err := hostcfg.EnsureDir(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	logPath := hostcfg.Path("logs/agent.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > 5<<20 {
		_ = os.Rename(logPath, logPath+".1")
	}
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		if *toStderr {
			log.SetOutput(io.MultiWriter(lf, os.Stderr))
		} else {
			log.SetOutput(lf)
		}
	}
	ok, err := procutil.SingleInstance("GPUBharaAgent")
	if err != nil {
		log.Printf("single-instance check failed: %v", err)
	} else if !ok {
		log.Printf("another agent is already running; exiting")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	agent.New(version).Run(ctx)
}
