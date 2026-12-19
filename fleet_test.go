package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFleetIsolation(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "fleet")
	feed := filepath.Join(dir, "feed")
	for path, data := range map[string]string{config: `[{"id":"east","reserve_gib":1},{"id":"west","reserve_gib":2},{"id":"down","reserve_gib":3}]`, feed: fixture()} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var writes atomic.Int32
	for _, id := range []string{"east", "west", "down"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, pw, ok := r.BasicAuth()
			if !ok || pw != id+"pw" || user != id {
				t.Error("cross-box auth")
				w.WriteHeader(401)
				return
			}
			if id == "down" {
				w.WriteHeader(502)
				return
			}
			var req struct{ Method string }
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				t.Error("bad request")
				return
			}
			switch req.Method {
			case "torrent-get":
				fmt.Fprintf(w, `{"result":"success","arguments":{"torrents":[{"hashString":%q,"name":"private-name","metadataPercentComplete":1,"leftUntilDone":0,"totalSize":20,"haveValid":20,"status":6}]}}`, b)
			case "session-get":
				fmt.Fprintf(w, `{"result":"success","arguments":{"download-dir-free-space":%d}}`, 3*gib)
			case "torrent-add":
				if id != "east" {
					t.Error("wrong target")
				}
				writes.Add(1)
				fmt.Fprintf(w, `{"result":"success","arguments":{"torrent-added":{"hashString":%q}}}`, a)
			default:
				t.Error("unexpected method")
			}
		}))
		defer srv.Close()
		prefix := "SEEDKEEPER_" + strings.ToUpper(id) + "_"
		t.Setenv(prefix+"RPC", srv.URL)
		t.Setenv(prefix+"USER", id)
		t.Setenv(prefix+"PASSWORD", id+"pw")
	}
	t.Setenv("SEEDKEEPER_PASSWORD", "wrong")
	p := panel{private: true, file: feed}
	if err := p.setupFleet(config, dir); err != nil {
		t.Fatal(err)
	}
	d := p.fleetStats(t.Context())
	if len(d.Boxes) != 3 || d.UniqueTorrents != 1 || d.UniqueFullSeeds != 1 || d.Boxes[2].Online || !d.Boxes[0].Online || !d.Boxes[1].Online || *d.Boxes[0].Margin != 2*gib || *d.Boxes[1].Margin != gib {
		t.Fatal(d)
	}
	if !d.Boxes[0].Snapshot || d.Boxes[0].Matched != 0 {
		t.Fatal("snapshot available but no inventory hashes match", d)
	}
	raw, _ := json.Marshal(d)
	for _, secret := range []string{"east", "west", "private-name", b, "http://"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("unexpected inventory in overview")
		}
	}
	if p.boxes[0].panel.path == p.boxes[1].panel.path {
		t.Fatal("shared history")
	}
	if _, err := p.detail("99"); err == nil {
		t.Fatal("invalid box")
	}
	for _, args := range [][]string{{"--fleet", config}, {"--box", "east", "--reserve-gib", "0"}, {"--fleet", config, "--box", "oops"}, {"--fleet", config, "--box", "east", "--reserve-gib", "0"}} {
		if _, err := run(append([]string{"apply", feed}, args...)); err == nil {
			t.Fatal("accepted unsafe selection")
		}
	}
	if writes.Load() != 0 {
		t.Fatal("unexpected writes")
	}
	t.Setenv("SEEDKEEPER_DOWN_RPC", "")
	t.Run("duplicate endpoint", func(t *testing.T) {
		t.Setenv("SEEDKEEPER_WEST_RPC", os.Getenv("SEEDKEEPER_EAST_RPC")+"/transmission/rpc")
		for _, verb := range []string{"plan", "apply"} {
			if _, err := run([]string{verb, feed, "--fleet", config, "--box", "east"}); err == nil || err.Error() != "duplicate fleet RPC endpoint" {
				t.Fatal(verb, err)
			}
		}
	})
	for _, target := range []string{"west", "east"} {
		_, err := run([]string{"apply", feed, "--fleet", config, "--box", target})
		if err != nil {
			t.Fatal(err)
		}
	}
	if writes.Load() != 1 {
		t.Fatal("expected one write")
	}
}
func TestInvalidFleet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fleet")
	for _, data := range []string{`[]`, `[{"id":"../bad","reserve_gib":1}]`, `[{"id":"a"}]`, `[{"id":"a","reserve_gib":0,"reserve_gib":1}]`, `[{"id":"a","reserve_gib":0},{"id":"a","reserve_gib":1}]`} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadFleet(path); err == nil {
			t.Fatal(data)
		}
	}
}

func TestFleetSharesOutstandingRead(t *testing.T) {
	p := &panel{}
	p.mu.Lock()
	first := p.startFleetRead()
	second := p.startFleetRead()
	p.mu.Unlock()
	<-first.done
	if first != second || first.err != nil {
		t.Fatal("expected one shared read")
	}
	fleet := panel{boxes: []box{{"demo", p}}}
	stats := fleet.fleetStats(t.Context()).Boxes[0]
	if stats.Matched != 12 || !stats.Updated.Equal(first.data.Updated) {
		t.Fatal(stats)
	}
}
