// Package netcheck measures a host's internet download, upload and latency.
//
// DEFAULT (guess): bandwidth and latency are measured against Cloudflare's
// public speed test (speed.cloudflare.com), which has a server in Dhaka, so
// the numbers reflect in-country quality. Once the platform's Dhaka relay
// exists, point SpeedTestBase at it instead. If Cloudflare cannot be reached,
// the control server's own /api/v1/speed endpoints are used.
package netcheck

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptrace"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/akiko98/gpu-bhara/internal/hwcheck"
)

var SpeedTestBase = "https://speed.cloudflare.com"

type Target struct {
	Name    string
	Client  *http.Client
	DownURL func(bytes int) string
	UpURL   string
	PingURL string
}

func Cloudflare() Target {
	return Target{
		Name:    "speed.cloudflare.com",
		Client:  &http.Client{Timeout: 30 * time.Second},
		DownURL: func(n int) string { return fmt.Sprintf("%s/__down?bytes=%d", SpeedTestBase, n) },
		UpURL:   SpeedTestBase + "/__up",
		PingURL: SpeedTestBase + "/__down?bytes=0",
	}
}

// ControlServer measures against the platform's own server.
func ControlServer(base string, c *http.Client) Target {
	return Target{
		Name:    "control server",
		Client:  c,
		DownURL: func(n int) string { return fmt.Sprintf("%s/api/v1/speed/down?bytes=%d", base, n) },
		UpURL:   base + "/api/v1/speed/up",
		PingURL: base + "/api/v1/ping",
	}
}

const (
	streams  = 4
	phaseDur = 8 * time.Second
)

// Latency sends n small requests on a warm connection and returns the median
// and the jitter (mean absolute difference between samples) in ms.
func Latency(ctx context.Context, t Target, n int) (median, jitter float64, err error) {
	var samples []float64
	// warm up the TLS connection
	if err := get(ctx, t.Client, t.PingURL, nil); err != nil {
		return 0, 0, err
	}
	for i := 0; i < n; i++ {
		var start, first time.Time
		trace := &httptrace.ClientTrace{
			WroteRequest:         func(httptrace.WroteRequestInfo) { start = time.Now() },
			GotFirstResponseByte: func() { first = time.Now() },
		}
		if err := get(httptrace.WithClientTrace(ctx, trace), t.Client, t.PingURL, nil); err != nil {
			return 0, 0, err
		}
		if !start.IsZero() && !first.IsZero() {
			samples = append(samples, float64(first.Sub(start).Microseconds())/1000)
		}
	}
	if len(samples) == 0 {
		return 0, 0, fmt.Errorf("no latency samples")
	}
	for i := 1; i < len(samples); i++ {
		jitter += math.Abs(samples[i] - samples[i-1])
	}
	if len(samples) > 1 {
		jitter /= float64(len(samples) - 1)
	}
	sort.Float64s(samples)
	return samples[len(samples)/2], jitter, nil
}

func get(ctx context.Context, c *http.Client, url string, count *atomic.Int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	if count == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	buf := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(buf)
		count.Add(int64(n))
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// run keeps `streams` transfers going for phaseDur and returns Mbps, ignoring
// the first second (TCP slow start).
func run(ctx context.Context, one func(ctx context.Context, count *atomic.Int64) error) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, phaseDur)
	defer cancel()
	var count atomic.Int64
	var wg sync.WaitGroup
	var firstErr atomic.Value
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if err := one(ctx, &count); err != nil && ctx.Err() == nil {
					firstErr.CompareAndSwap(nil, err)
					return
				}
			}
		}()
	}
	select {
	case <-time.After(time.Second):
	case <-ctx.Done():
	}
	base, t0 := count.Load(), time.Now()
	wg.Wait()
	secs := time.Since(t0).Seconds()
	moved := count.Load() - base
	if moved <= 0 || secs <= 0 {
		if e, ok := firstErr.Load().(error); ok {
			return 0, e
		}
		return 0, fmt.Errorf("no data transferred")
	}
	return float64(moved) * 8 / secs / 1e6, nil
}

func Download(ctx context.Context, t Target) (float64, error) {
	return run(ctx, func(ctx context.Context, c *atomic.Int64) error {
		return get(ctx, t.Client, t.DownURL(25_000_000), c)
	})
}

// countingReader counts bytes as the HTTP client sends them.
type countingReader struct {
	r io.Reader
	c *atomic.Int64
}

func (cr *countingReader) Read(p []byte) (int, error) {
	n, err := cr.r.Read(p)
	cr.c.Add(int64(n))
	return n, err
}

func Upload(ctx context.Context, t Target) (float64, error) {
	payload := make([]byte, 8_000_000)
	_, _ = rand.Read(payload)
	return run(ctx, func(ctx context.Context, c *atomic.Int64) error {
		body := &countingReader{r: bytes.NewReader(payload), c: c}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.UpURL, body)
		if err != nil {
			return err
		}
		req.ContentLength = int64(len(payload))
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, err := t.Client.Do(req)
		if err != nil {
			return err
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("upload: HTTP %d", resp.StatusCode)
		}
		return nil
	})
}

// Measure runs latency, download and upload against the first target that
// answers, and the latency to the control server if one is given.
func Measure(ctx context.Context, targets []Target, server *Target) *hwcheck.NetResult {
	res := &hwcheck.NetResult{MeasuredAt: time.Now()}
	var errs []string
	for _, t := range targets {
		lat, jit, err := Latency(ctx, t, 10)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", t.Name, err))
			continue
		}
		res.LatencyMs, res.JitterMs, res.SpeedTestHost = lat, jit, t.Name
		if res.DownloadMbps, err = Download(ctx, t); err != nil {
			errs = append(errs, fmt.Sprintf("download: %v", err))
		}
		if res.UploadMbps, err = Upload(ctx, t); err != nil {
			errs = append(errs, fmt.Sprintf("upload: %v", err))
		}
		break
	}
	if server != nil {
		if lat, _, err := Latency(ctx, *server, 5); err == nil {
			res.ServerLatency = lat
		}
	}
	if len(errs) > 0 {
		res.Error = fmt.Sprint(errs)
	}
	return res
}
