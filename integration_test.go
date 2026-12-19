package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCLIContract(t *testing.T) {
	t.Setenv("SEEDKEEPER_RPC", "http://example.invalid")
	file := filepath.Join(t.TempDir(), "feed")
	for _, tc := range []struct{ name, body, args string }{
		{"usage", "", "invalid"}, {"missing", "", "plan ABSENT --reserve-gib 0"},
		{"negative", "", "apply FILE --reserve-gib -1"}, {"start", "", "plan FILE --reserve-gib 0 --start"},
		{"broken", "{", "apply FILE --reserve-gib 0"}, {"stale", `{"rows":[],"stats":{"scrape_time":"2000-01-01T00:00:00Z"}}`, "apply FILE --reserve-gib 0"},
		{"remote HTTP", fixture(), "apply FILE --reserve-gib 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			args := strings.Fields(tc.args)
			for i, v := range args {
				if v == "FILE" {
					args[i] = file
				}
				if v == "ABSENT" {
					args[i] = file + ".missing"
				}
			}
			var out, err bytes.Buffer
			var fault map[string]string
			if cli(t.Context(), args, &out, &err) != 1 || out.Len() != 0 || json.Unmarshal(err.Bytes(), &fault) != nil || fault["write_state"] != "none" || fault["error"] == "" {
				t.Fatal(out.String(), err.String())
			}
		})
	}
	var out bytes.Buffer
	var result report
	if cli(t.Context(), []string{"demo"}, &out, io.Discard) != 0 || json.Unmarshal(out.Bytes(), &result) != nil || result.Remaining != gib || len(result.Selected) != 1 {
		t.Fatal(out.String())
	}
	out.Reset()
	if cli(t.Context(), []string{"dashboard", "--help"}, &out, io.Discard) != 0 || !strings.Contains(out.String(), "--private") {
		t.Fatal(out.String())
	}
	t.Setenv("SEEDKEEPER_RPC", "")
	if endpoint() != "http://127.0.0.1:9091/transmission/rpc" {
		t.Fatal("unexpected default endpoint")
	}
}

func TestDashboardFlags(t *testing.T) {
	t.Setenv("SEEDKEEPER_RPC", "http://example.invalid")
	for _, flags := range []string{"--invalid", "--port 65536", "--demo --feed f", "--capacity-gib 5", "--reserve-gib 2", "--reserve-gib 1 --history-dir main.go"} {
		var out, err bytes.Buffer
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		code := cli(ctx, strings.Fields("dashboard "+flags), &out, &err)
		cancel()
		if code != 1 || out.Len() != 0 || err.Len() == 0 {
			t.Fatalf("accepted %s", flags)
		}
	}
}

// Exercise real loopback sockets, including the initial background poll and
// the URL printed to the operator. Only Transmission is simulated.
func TestDashboardLifecycle(t *testing.T) {
	for _, demo := range []bool{false, true} {
		t.Run(fmt.Sprintf("demo=%t", demo), func(t *testing.T) {
			t.Setenv("SEEDKEEPER_PASSWORD", "secret")
			var calls atomic.Int32
			rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var req struct{ Method string }
				if json.NewDecoder(r.Body).Decode(&req) != nil {
					t.Error("malformed request")
					return
				}
				switch req.Method {
				case "torrent-get":
					fmt.Fprintf(w, `{"result":"success","arguments":{"torrents":[{"hashString":%q,"name":"private-name","metadataPercentComplete":1,"leftUntilDone":123}]}}`, a)
				case "session-get":
					fmt.Fprintf(w, `{"result":"success","arguments":{"download-dir-free-space":%d}}`, 4*gib)
				default:
					t.Error("unexpected RPC", req.Method)
				}
			}))
			defer rpc.Close()
			t.Setenv("SEEDKEEPER_RPC", rpc.URL)
			dir := t.TempDir()
			args := []string{"dashboard", "--port", "0", "--private"}
			if demo {
				args = append(args, "--demo")
			} else {
				args = append(args, "--reserve-gib", "1", "--capacity-gib", "8", "--history-dir", dir)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			rd, wr := io.Pipe()
			defer rd.Close()
			var stderr bytes.Buffer
			done := make(chan int, 1)
			go func() { done <- cli(ctx, args, wr, &stderr); wr.Close() }()
			link, err := bufio.NewReader(rd).ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			base, key, _ := strings.Cut(strings.TrimSpace(link), "#")
			if !strings.HasPrefix(base, "http://127.0.0.1:") || (key == "") != demo {
				t.Fatal("invalid launch URL")
			}
			req, err := http.NewRequestWithContext(ctx, "GET", base+"stats", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Panel", "1")
			if !demo {
				resp, e := http.DefaultClient.Do(req)
				if e != nil {
					t.Fatal(e)
				}
				resp.Body.Close()
				if resp.StatusCode != 403 {
					t.Fatal("accepted unauthenticated access")
				}
				req.Header.Set("Authorization", "Bearer "+key)
			}
			resp, e := http.DefaultClient.Do(req)
			if e != nil {
				t.Fatal(e)
			}
			body, e := io.ReadAll(resp.Body)
			resp.Body.Close()
			var d overview
			if e != nil || resp.StatusCode != 200 || json.Unmarshal(body, &d) != nil || d.Demo != demo || !d.Private || bytes.Contains(body, []byte("private-name")) || bytes.Contains(body, []byte("secret")) {
				t.Fatal("invalid or sensitive dashboard response")
			}
			cancel()
			select {
			case code := <-done:
				if code != 0 {
					t.Fatal(stderr.String())
				}
			case <-time.After(3 * time.Second):
				t.Fatal("server did not stop")
			}
			if demo {
				if calls.Load() != 0 {
					t.Fatal("demo contacted RPC")
				}
			} else {
				if calls.Load() != 2 || d.Margin == nil || *d.Margin != 3*gib-123 || d.Capacity != 8*gib {
					t.Fatal("unexpected budget or uncached RPC calls")
				}
				if _, e := os.Stat(filepath.Join(dir, "seedkeeper-trends-v1.json")); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestRefuseInvalidInventory(t *testing.T) {
	first := torrent{a, ptr(1.0), ptr(int64(math.MaxInt64))}
	for _, inv := range [][]torrent{{first, first}, {first, {b, ptr(1.0), ptr(int64(2))}}} {
		if _, err := plan(nil, inv, 0, 0, 2, ""); err == nil {
			t.Fatal("accepted duplicate or overflowing inventory")
		}
	}
}
