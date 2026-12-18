package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

var a = strings.Repeat("a", 40)
var b = strings.Repeat("a", 39) + "b"
var c = strings.Repeat("c", 40)

func ptr[T any](n T) *T { return &n }
func TestPlan(t *testing.T) {
	rows := map[string]item{a: {a, 1, 8, ""}, b: {b, 2, 2, ""}, c: {c, 0, 1, ""}}
	for _, tc := range []struct {
		free int64
		want string
	}{{10, a}, {9, b}, {12, a + b}, {1, ""}} {
		p, e := plan(rows, nil, tc.free, 2, 2, "")
		got := ""
		for _, r := range p.Selected {
			got += r.Hash
		}
		if e != nil || got != tc.want {
			t.Fatal(tc, p, e)
		}
	}
	inv := []torrent{{strings.ToUpper(a), ptr(1.0), ptr(int64(4))}}
	for _, free := range []int64{6, 7} {
		p, e := plan(rows, inv, free, 1, 2, "")
		if e != nil || len(p.Selected) != int(free-6) {
			t.Fatal(p, e)
		}
	}
	inv[0].Meta = ptr(0.0)
	p, e := plan(rows, inv, 10, 1, 2, "")
	if e != nil || p.Remaining != 1 || len(p.Selected) != 0 {
		t.Fatal(p, e)
	}
	if _, e = plan(nil, inv, 10, 1, 2, ""); e == nil {
		t.Fatal("unknown pending size")
	}
	rows[b] = item{b, 1, 8, ""}
	p, _ = plan(rows, nil, 8, 0, 2, "salt")
	q, _ := plan(rows, nil, 8, 0, 2, "salt")
	if !reflect.DeepEqual(p, q) {
		t.Fatal("unstable")
	}
}
func fixture() string {
	return fmt.Sprintf(`{"stats":{"scrape_time":%q},"rows":[{"btih":%q,"data_size_gb":1,"live_seeders":1}]}`, time.Now().UTC().Format(time.RFC3339), a)
}
func TestCatalog(t *testing.T) {
	var s snapshot
	if err := json.Unmarshal([]byte(fixture()), &s); err != nil {
		t.Fatal(err)
	}
	for _, age := range []int{-1, 19} {
		if _, e := catalog(s, s.Stats.Time.Add(time.Duration(age)*time.Hour)); e == nil {
			t.Fatal(age)
		}
	}
	s.Rows[0].Size = ptr(0.0)
	rows, e := catalog(s, time.Now())
	if e != nil || rows[a].Bytes != 0 {
		t.Fatal(rows, e)
	}
	s.Rows = append(s.Rows, s.Rows[0])
	if _, e := catalog(s, time.Now()); e == nil {
		t.Fatal("duplicate")
	}
	s.Rows = s.Rows[:1]
	s.Rows[0].Hash = "bad"
	if _, e := catalog(s, time.Now()); e == nil {
		t.Fatal("invalid hash")
	}
}
func TestTransport(t *testing.T) {
	for _, u := range []string{"http://example.org", "https://user:pw@example.org", "https://example.org?secret=x"} {
		if _, e := connect(u); e == nil {
			t.Fatal("accepted unsafe endpoint")
		}
	}
}
func TestCLI(t *testing.T) {
	file := t.TempDir() + "/feed.json"
	if err := os.WriteFile(file, []byte(fixture()), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"plan", "apply", "start", "duplicate", "partial"} {
		t.Run(mode, func(t *testing.T) {
			var inv []torrent = []torrent{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Transmission-Session-Id") != "test" {
					w.Header().Set("X-Transmission-Session-Id", "test")
					w.WriteHeader(409)
					return
				}
				var req struct {
					Method    string
					Arguments struct {
						Filename string
						Paused   *bool
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				out := map[string]any{}
				switch req.Method {
				case "torrent-get":
					out["torrents"] = inv
				case "session-get":
					out["download-dir-free-space"] = 3 * gib
				case "torrent-add":
					if len(inv) > 0 || mode == "plan" || req.Arguments.Filename != "magnet:?xt=urn:btih:"+a || req.Arguments.Paused == nil || *req.Arguments.Paused != (mode != "start") {
						t.Error("unexpected write")
					}
					inv = append(inv, torrent{a, ptr(0.0), ptr(int64(0))})
					if mode == "partial" {
						w.WriteHeader(500)
						return
					}
					key := "torrent-added"
					if mode == "duplicate" {
						key = "torrent-duplicate"
					}
					out[key] = inv[0]
				default:
					t.Error("unexpected method")
				}
				json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": out})
			}))
			defer srv.Close()
			t.Setenv("SEEDKEEPER_RPC", srv.URL)
			t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
			args := []string{"apply", file, "--reserve-gib", "1"}
			if mode == "plan" {
				args[0] = "plan"
			}
			if mode == "start" {
				args = append(args, "--start")
			}
			p, e := run(args)
			if mode == "partial" {
				if e == nil {
					t.Fatal("missing failure")
				}
			} else {
				want := map[string]string{"plan": "", "apply": "paused", "start": "requested", "duplicate": "duplicate"}[mode]
				if e != nil || len(p.Selected) != 1 || p.Selected[0].Result != want {
					t.Fatal(p, e)
				}
			}
			if mode != "plan" {
				p, e = run(args)
				if e != nil || len(p.Selected) != 0 {
					t.Fatal(p, e)
				}
			}
		})
	}
}

func TestBudgetFloor(t *testing.T) {
	rows := map[string]item{a: {a, 1, gib, ""}, b: {b, 1, 7 * gib, ""}}
	p, e := plan(rows, []torrent{{a, ptr(0.2), ptr(int64(8 * gib))}}, 10*gib, gib, 2, "")
	if e != nil || p.Remaining != gib || len(p.Selected) != 0 {
		t.Fatal(p, e)
	}
}

func TestLimits(t *testing.T) {
	for _, s := range []string{"{} ", "{}{}"} {
		if readJSON(strings.NewReader(s), new(any), 2) {
			t.Fatal("accepted oversized JSON")
		}
	}
	if readJSON(strings.NewReader("{}{}"), new(any), 100) {
		t.Fatal("accepted trailing object")
	}
}

func TestRedirect(t *testing.T) {
	t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/target" {
			t.Error("followed redirect")
		}
		http.Redirect(w, r, "/target", 302)
	}))
	defer srv.Close()
	cl, _ := connect(srv.URL)
	if err := cl.call("session-get", nil, new(any)); err == nil {
		t.Fatal("redirect should fail")
	}
}

func TestPartialBatchAndDecimalFlags(t *testing.T) {
	t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
	file := t.TempDir() + "/feed.json"
	data := strings.Replace(fixture(), "]}", fmt.Sprintf(`,{"btih":%q,"live_seeders":10,"data_size_gb":1}]}`, b), 1)
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method    string
			Arguments struct{ Filename string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		switch req.Method {
		case "session-get":
			fmt.Fprintf(w, `{"result":"success","arguments":{"download-dir-free-space":%d}}`, 103*gib)
		case "torrent-get":
			fmt.Fprint(w, `{"result":"success","arguments":{"torrents":[]}}`)
		case "torrent-add":
			if strings.HasSuffix(req.Arguments.Filename, b) {
				w.WriteHeader(500)
				return
			}
			fmt.Fprintf(w, `{"result":"success","arguments":{"torrent-added":{"hashString":%q}}}`, a)
		}
	}))
	defer srv.Close()
	t.Setenv("SEEDKEEPER_RPC", srv.URL)
	args := []string{"plan", file, "--reserve-gib", "0100", "--max-seeders", "010"}
	p, e := run(args)
	if e != nil || len(p.Selected) != 2 || p.Remaining >= gib {
		t.Fatal(p, e)
	}
	args[0] = "apply"
	p, e = run(args)
	if e == nil || len(p.Selected) != 2 || p.Selected[0].Result != "paused" || p.Selected[1].Result != "unknown" {
		t.Fatal(p, e)
	}
}
