package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPanelAccess(t *testing.T) {
	const addr = "127.0.0.1:8080"
	p := panel{client: &client{}, token: "synthetic"}
	handler := p.handler(addr)
	for _, v := range []struct{ method, host, origin, token string }{
		{"POST", addr, "", "synthetic"}, {"GET", "other", "", "synthetic"}, {"GET", addr, "https://example.org", "synthetic"}, {"GET", addr, "", "wrong"}, {"GET", addr, "", ""},
	} {
		r := httptest.NewRequest(v.method, "http://"+v.host+"/stats", nil)
		r.Header.Set("X-Panel", "1")
		r.Header.Set("Origin", v.origin)
		r.Header.Set("Authorization", "Bearer "+v.token)
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	for _, path := range []string{"/", "/app.js", "/style.css"} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest("GET", "http://"+addr+path, nil))
		if w.Code != 200 || w.Body.Len() == 0 || w.Header().Get("Content-Security-Policy") == "" {
			t.Fatal(path)
		}
	}
}
func TestPanelDemo(t *testing.T) {
	d, e := new(panel).data()
	if e != nil || !d.Demo || len(d.Rows) != 12 || d.Margin == nil || d.Snapshot == nil {
		t.Fatal(e, d)
	}
}
func TestPanelRPC(t *testing.T) {
	t.Setenv("SEEDKEEPER_PASSWORD", "synthetic")
	file := t.TempDir() + "/snapshot"
	if err := os.WriteFile(file, []byte(fixture()), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		left  string
		valid bool
	}{{"50", true}, {"null", false}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Method string }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			switch req.Method {
			case "torrent-get":
				fmt.Fprintf(w, `{"result":"success","arguments":{"torrents":[{"name":"%s","hashString":"%s","status":4,"metadataPercentComplete":1,"leftUntilDone":%s}]}}`, a, a, tc.left)
			case "session-get":
				fmt.Fprint(w, `{"result":"success","arguments":{"download-dir-free-space":200}}`)
			default:
				t.Error("unexpected RPC", req.Method)
			}
		}))
		defer srv.Close()
		cl, _ := connect(srv.URL)
		p := panel{client: cl, token: "test", file: file, reserve: 100}
		r := httptest.NewRequest("GET", "http://127.0.0.1/stats", nil)
		r.Header.Set("X-Panel", "1")
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		p.handler("127.0.0.1")(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), a) {
			t.Fatal(w.Code, w.Body.String())
		}
		d := p.last
		if d.Snapshot == nil || d.Counts[1] != 1 || *d.Rows[0].Seeds != 1 || d.Rows[0].Name != "Unnamed magnet" || d.Rows[0].Status != 4 {
			t.Fatal(d)
		}
		if (d.Margin != nil) != tc.valid || tc.valid && *d.Margin != 50 {
			t.Fatal(d)
		}
		p.file = ""
		p.last.Updated = time.Time{}
		d, e := p.data()
		if e != nil || d.Snapshot != nil || d.Rows[0].Seeds != nil {
			t.Fatal(e, d)
		}
	}
}
