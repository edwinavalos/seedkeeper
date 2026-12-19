package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRejectRepeatedFlags(t *testing.T) {
	for _, opts := range []string{
		"--reserve-gib 0100 -reserve-gib=0", "--start=false --start", "--private --private=false", "--feed a --feed b", "--max-seeders 1 --max-seeders=7",
	} {
		args := strings.Fields(opts)
		if strings.Contains(opts, "private") || strings.Contains(opts, "feed") {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if e := dashboard(ctx, append([]string{"--port", "0", "--reserve-gib", "1"}, args...), io.Discard); e == nil || !strings.Contains(e.Error(), "invalid dashboard arguments") {
				t.Fatalf("%q: %v", opts, e)
			}
		} else {
			if !strings.Contains(opts, "reserve") {
				args = append(args, "--reserve-gib", "1")
			}
			if _, e := run(append([]string{"apply", "missing"}, args...)); e == nil || !strings.Contains(e.Error(), "invalid flags") {
				t.Fatalf("%q: %v", opts, e)
			}
		}
	}
}

func TestAmbiguousSelectionInput(t *testing.T) {
	var calls atomic.Int32
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) }))
	defer rpc.Close()
	t.Setenv("SEEDKEEPER_RPC", rpc.URL)
	t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
	file := t.TempDir() + "/feed"
	for _, tc := range [][2]string{
		{`"rows":`, `"rows":[],"rows":`},
		{`"stats":`, `"Stats":`},
		{`"scrape_time":`, `"scrape_time":null,"scrape_time":`},
		{`"btih":`, `"BTIH":"bad","btih":`},
		{`"btih":`, `"b\u0074ih":"bad","btih":`},
		{`"live_seeders":`, `"live_seeders":0,"live_seeders":`},
		{`"data_size_gb":`, `"DATA_SIZE_GB":`},
	} {
		text := strings.Replace(fixture(), tc[0], tc[1], 1)
		if !json.Valid([]byte(text)) {
			t.Fatal("invalid fixture")
		}
		if e := os.WriteFile(file, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := run([]string{"apply", file, "--reserve-gib", "1"}); e == nil || calls.Load() != 0 {
			t.Fatalf("accepted ambiguous key %s", tc[1])
		}
	}
	var s snapshot
	text := strings.Replace(fixture(), `"btih":`, `"extra":{"BTIH":"ignore"},"other":1,"other":2,"btih":`, 1)
	if e := json.Unmarshal([]byte(text), &s); e != nil || len(s.Rows) != 1 || s.Rows[0].Hash != a {
		t.Fatal("unrelated fields changed selection")
	}
}

func TestPanelRejectsInjectedEstimate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"result":"success","arguments":{"download-dir-free-space":500,"torrents":[{"hashString":%q,"metadataPercentComplete":0,"leftUntilDone":0,"Seeds":1,"Estimate":100,"Issues":["fake"],"Replica":true}]}}`, a)
	}))
	defer srv.Close()
	t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
	cl, _ := connect(srv.URL)
	p := panel{client: cl}
	d, e := p.data()
	if e != nil || d.Margin != nil || d.Rows[0].Seeds != nil || d.Rows[0].Estimate != 0 || d.Rows[0].Replica || d.Summary.Unknown != 1 {
		t.Fatal(d, e)
	}
}

func TestSummaryOverflow(t *testing.T) {
	known := transfer{torrent: torrent{Meta: ptr(1.0), Left: ptr(int64(math.MaxInt64))}}
	estimated := transfer{torrent: torrent{Meta: ptr(0.0), Left: ptr(int64(0))}, Estimate: math.MaxInt64}
	copy1 := transfer{torrent: torrent{Meta: ptr(1.0), Left: ptr(int64(0))}, Status: 6, Seeds: ptr(1), TotalSize: math.MaxInt64, HaveValid: math.MaxInt64}
	copy2 := copy1
	copy2.Seeds = ptr(4)
	for _, pair := range [][]transfer{{known, known}, {estimated, estimated}, {known, estimated}, {copy1, copy1}, {copy1, copy2}} {
		d := overview{Rows: pair}
		if d.summarize() == nil {
			t.Fatal("overflow accepted")
		}
	}
}

func TestHistoryClockCorrection(t *testing.T) {
	dir := t.TempDir()
	p := panel{}
	if e := p.openHistory(dir); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Truncate(interval)
	for _, delta := range []time.Duration{-2 * interval, interval, 0, time.Minute, 0} {
		d := overview{Updated: now.Add(delta)}
		p.record(&d)
		if d.SaveFailed {
			t.Fatal("save failed")
		}
	}
	var next panel
	if e := next.openHistory(dir); e != nil || len(next.points) != 2 || !next.points[1].At.Equal(now) {
		t.Fatal(e, next.points)
	}
}

func TestPanelCancelDuringPoll(t *testing.T) {
	reached := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		reached <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	t.Setenv("SEEDKEEPER_RPC", srv.URL)
	t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
	args := []string{"--port", "0", "--reserve-gib", "1"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rd, wr := io.Pipe()
	rd.Close()
	defer wr.Close()
	if e := dashboard(ctx, args, wr); e == nil {
		t.Fatal("failed output accepted")
	}
	done := make(chan error, 1)
	go func() { done <- dashboard(ctx, args, io.Discard) }()
	select {
	case <-reached:
	case <-time.After(3 * time.Second):
		t.Fatal("no poll")
	}
	cancel()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("poll delayed shutdown")
	}
}
