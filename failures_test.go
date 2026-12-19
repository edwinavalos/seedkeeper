package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestApplyFailureContract(t *testing.T) {
	t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
	file := filepath.Join(t.TempDir(), "feed")
	if err := os.WriteFile(file, []byte(fixture()), 0600); err != nil {
		t.Fatal(err)
	}
	for _, fault := range []string{"unauthorized", "session loop", "bad disk reply", "missing disk", "wrong hash", "lost reply"} {
		t.Run(fault, func(t *testing.T) {
			var adds, calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var q struct{ Method string }
				if json.NewDecoder(r.Body).Decode(&q) != nil {
					t.Error("malformed request")
					return
				}
				switch q.Method {
				case "torrent-get":
					if fault == "unauthorized" {
						http.Error(w, "sensitive body", 401)
						return
					}
					if fault == "session loop" {
						w.Header().Set("X-Transmission-Session-Id", "retry")
						w.WriteHeader(409)
						return
					}
					fmt.Fprint(w, `{"result":"success","arguments":{"torrents":[]}}`)
				case "session-get":
					if fault == "bad disk reply" {
						fmt.Fprint(w, "sensitive body")
						return
					}
					if fault == "missing disk" {
						fmt.Fprint(w, `{"result":"success","arguments":{}}`)
						return
					}
					fmt.Fprintf(w, `{"result":"success","arguments":{"download-dir-free-space":%d}}`, 4*gib)
				case "torrent-add":
					adds.Add(1)
					if fault == "lost reply" {
						http.Error(w, "sensitive body", 500)
						return
					}
					fmt.Fprintf(w, `{"result":"success","arguments":{"torrent-added":{"hashString":%q}}}`, b)
				default:
					t.Error("unexpected RPC")
				}
			}))
			defer srv.Close()
			t.Setenv("SEEDKEEPER_RPC", srv.URL)
			var out, err bytes.Buffer
			var failure struct {
				State     string `json:"write_state"`
				Attempted []item
			}
			code := cli(t.Context(), []string{"apply", file, "--reserve-gib", "1"}, &out, &err)
			if code != 1 || out.Len() != 0 || strings.Contains(err.String(), "sensitive body") || json.Unmarshal(err.Bytes(), &failure) != nil {
				t.Fatal("invalid failure contract")
			}
			if fault == "wrong hash" || fault == "lost reply" {
				if adds.Load() != 1 || failure.State != "unknown" || len(failure.Attempted) != 1 || failure.Attempted[0].Hash != a || failure.Attempted[0].Result != "unknown" {
					t.Fatal("unsafe retry or ambiguous response", failure)
				}
			} else if adds.Load() != 0 || failure.State != "none" || len(failure.Attempted) != 0 {
				t.Fatal("unexpected write")
			}
			if fault == "session loop" && calls.Load() != 2 {
				t.Fatal("unbounded or missing handshake retry")
			}
		})
	}
}

func TestDashboardOutage(t *testing.T) {
	t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
	for _, fault := range []string{"offline", "inventory", "session", "free space"} {
		t.Run(fault, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if fault == "inventory" || fault == "session" && n == 2 {
					http.Error(w, "private", 500)
					return
				}
				fmt.Fprint(w, `{"result":"success","arguments":{"torrents":[]}}`)
			}))
			defer srv.Close()
			if fault == "offline" {
				srv.Close()
			}
			c, _ := connect(srv.URL)
			p := panel{client: c, token: "test"}
			handler := p.handler("127.0.0.1")
			for range 2 {
				r := httptest.NewRequest("GET", "http://127.0.0.1/stats", nil)
				r.Header.Set("X-Panel", "1")
				r.Header.Set("Authorization", "Bearer test")
				w := httptest.NewRecorder()
				handler(w, r)
				if w.Code != 502 || strings.Contains(w.Body.String(), "private") {
					t.Fatal("outage concealed or details leaked")
				}
			}
			if calls.Load() != map[string]int32{"offline": 0, "inventory": 1, "session": 2, "free space": 2}[fault] {
				t.Fatal("failed requests not cached")
			}
		})
	}
}

func TestFeedBands(t *testing.T) {
	var s snapshot
	text := fmt.Sprintf(`{"stats":{"scrape_time":%q},"rows":[`, time.Now().UTC().Format(time.RFC3339))
	for i, n := range []int{0, 1, 2, 3, 5, 6} {
		if i > 0 {
			text += ","
		}
		text += fmt.Sprintf(`{"btih":"%040x","live_seeders":%d,"data_size_gb":1}`, i, n)
	}
	if e := json.Unmarshal([]byte(text+"]}"), &s); e != nil {
		t.Fatal(e)
	}
	var d overview
	d.match(s)
	if d.Counts != [4]int{1, 2, 2, 1} {
		t.Fatal(d.Counts)
	}
	s.Stats.Time = time.Now().Add(-24 * time.Hour)
	d = overview{}
	d.match(s)
	if d.Snapshot != nil || d.Counts != [4]int{} {
		t.Fatal("stale snapshot displayed")
	}
}
func TestHistoryFailureKeepsReadings(t *testing.T) {
	dir := t.TempDir()
	p := panel{path: filepath.Join(dir, "missing", "history.json")}
	d := overview{Updated: time.Now(), Free: 42}
	p.record(&d)
	if !d.SaveFailed || len(d.History) != 1 || d.History[0].Free != 42 {
		t.Fatal("history silently lost")
	}
	path := filepath.Join(dir, "seedkeeper-trends-v1.json")
	bad, _ := json.Marshal(history{1, []point{{At: time.Now().Add(24 * time.Hour)}}})
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if new(panel).openHistory(dir) == nil {
		t.Fatal("accepted future history")
	}
}
