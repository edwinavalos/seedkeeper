package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed dashboard/index.html dashboard/style.css dashboard/app.js
var assets embed.FS

// wireTransfer accepts only fields requested from Transmission. Snapshot and
// assessment fields belong exclusively to local calculations.
type wireTransfer struct {
	torrent
	Name                                                                             string
	Status, RateDownload, RateUpload, TotalSize, UploadedEver, PeersConnected, Error int64
	PercentDone                                                                      float64
	HaveValid                                                                        int64
}
type transfer struct {
	Alias string
	torrent
	Name                                                                             string
	Status, RateDownload, RateUpload, TotalSize, UploadedEver, PeersConnected, Error int64
	PercentDone                                                                      float64
	HaveValid                                                                        int64
	Issues                                                                           []string
	Replica                                                                          bool
	Pending                                                                          *int64
	Seeds                                                                            *int
	Estimate                                                                         int64
}
type overview struct {
	identities              []string
	Private                 bool
	History                 []point
	SaveFailed              bool
	Summary                 totals
	Margin                  *int64
	Rows                    []transfer
	Free, Capacity, Reserve int64
	Updated                 time.Time
	Snapshot                *time.Time
	Counts                  [4]int
	Demo                    bool
}
type panel struct {
	shared            *sharedFeed
	boxes             []box
	flightMu          sync.Mutex
	flight            *fleetRead
	demoVariant       int
	ctx               context.Context
	private           bool
	aliasKey          string
	points            []point
	path              string
	saveFailed        bool
	mu                sync.Mutex
	client            *client
	file              string
	capacity, reserve int64
	last              overview
	token             string
	failed            time.Time
}

func (p *panel) data() (out overview, failure error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.failed) < 10*time.Second {
		return overview{}, errors.New("RPC temporarily unavailable")
	}
	defer func() {
		if failure != nil {
			p.failed = time.Now()
		}
	}()
	if time.Since(p.last.Updated) < 15*time.Second {
		return p.last, nil
	}
	d := overview{Capacity: p.capacity, Reserve: p.reserve}
	if p.client == nil {
		d = example()
		switch p.demoVariant {
		case 1:
			d.Free = 210 * gib
			d.Capacity = 512 * gib
			d.Reserve = 60 * gib
			d.Rows = d.Rows[2:10]
		case 2:
			d.Free = 85 * gib
			d.Capacity = 768 * gib
			d.Reserve = 50 * gib
			d.Rows = d.Rows[4:]
		}

	} else {
		ctx := p.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		var inv struct{ Torrents []wireTransfer }
		var disk struct {
			Free *int64 `json:"download-dir-free-space"`
		}
		fields := strings.Fields("hashString name status rateDownload rateUpload totalSize haveValid leftUntilDone percentDone metadataPercentComplete uploadedEver peersConnected error")
		if err := p.client.callContext(ctx, "torrent-get", map[string]any{"fields": fields}, &inv); err != nil {
			return d, err
		}
		if err := p.client.callContext(ctx, "session-get", map[string]any{}, &disk); err != nil {
			return d, err
		}
		if disk.Free == nil || *disk.Free < 0 || inv.Torrents == nil {
			return d, errors.New("incomplete Transmission data")
		}
		d.Free = *disk.Free
		d.Rows = make([]transfer, len(inv.Torrents))
		for i, r := range inv.Torrents {
			d.Rows[i] = transfer{torrent: r.torrent, Name: r.Name, Status: r.Status, RateDownload: r.RateDownload, RateUpload: r.RateUpload, TotalSize: r.TotalSize, HaveValid: r.HaveValid, UploadedEver: r.UploadedEver, PeersConnected: r.PeersConnected, Error: r.Error, PercentDone: r.PercentDone}
		}
		if p.file != "" {
			cache := p.shared
			if cache == nil {
				cache = &sharedFeed{}
			}
			if rows, stamp := cache.load(p.file); rows != nil {
				d.matchRows(rows, stamp)
			}
		}
	}
	d.Private = p.private
	if p.aliasKey == "" {
		p.aliasKey = rand.Text()
	}
	inv := make([]torrent, len(d.Rows))
	estimates := make(map[string]item)
	for i := range d.Rows {
		t := &d.Rows[i]
		inv[i] = t.torrent
		h := strings.ToLower(t.Hash)
		d.identities = append(d.identities, h)
		estimates[h] = item{Bytes: t.Estimate}
		if strings.Contains(strings.ToLower(t.Name), h) {
			t.Name = "Unnamed magnet"
		}
		mac := hmac.New(sha256.New, []byte(p.aliasKey))
		mac.Write([]byte(h))
		t.Alias = fmt.Sprintf("Torrent %X", mac.Sum(nil)[:4])
		if p.private {
			t.Name = t.Alias
		}
		t.Hash = ""
	}
	// A zero seeder limit budgets existing transfers without choosing any additions.
	if budget, err := plan(estimates, inv, d.Free, d.Reserve, 0, ""); err == nil {
		d.Margin = &budget.Remaining
	}
	d.Updated = time.Now()
	if err := d.summarize(); err != nil {
		return overview{}, err
	}
	p.record(&d)
	p.last = d
	return d, nil
}
func (d *overview) match(s snapshot) {
	rows, e := catalog(s, time.Now())
	if e != nil {
		return
	}
	d.matchRows(rows, s.Stats.Time)
}
func (d *overview) matchRows(rows map[string]item, stamp time.Time) {
	d.Snapshot = &stamp
	for _, r := range rows {
		switch {
		case r.Seeds == 0:
			d.Counts[0]++
		case r.Seeds <= 2:
			d.Counts[1]++
		case r.Seeds <= 5:
			d.Counts[2]++
		default:
			d.Counts[3]++
		}
	}
	for i := range d.Rows {
		t := &d.Rows[i]
		if r, ok := rows[strings.ToLower(t.Hash)]; ok {
			t.Seeds = &r.Seeds
			t.Estimate = r.Bytes
		}
	}
}
func example() overview {
	stamp := time.Now().Add(-2 * time.Hour)
	d := overview{Free: 620 * gib, Capacity: 1024 * gib, Reserve: 100 * gib, Demo: true, Snapshot: &stamp, Counts: [4]int{83, 129, 274, 612}}
	names := []string{"Coastal sound recordings", "Public domain maps", "Open star catalogue", "Regional climate records", "Botanical illustrations", "Historic weather logs", "Field recordings", "Mountain surveys", "Lunar atlas", "Photographic plates", "River basin surveys", "Historic newspapers"}
	for i, name := range names {
		seeds := []int{0, 1, 1, 2, 3, 4, 5, 7, 8, 10, 11, 19}[i]
		status := []int64{4, 6, 4, 6, 3, 4, 6, 6, 3, 6, 6, 6}[i]
		size := int64(20+i*3) * gib
		left := int64(0)
		if status == 4 {
			left = size / 3
		}
		if status == 3 {
			left = size
		}
		meta := 1.0
		t := transfer{Name: name, Seeds: &seeds, Status: status, TotalSize: size, PercentDone: 1 - float64(left)/float64(size)}
		t.Hash = fmt.Sprintf("%040x", i+1)
		t.HaveValid = size - left
		if i == 0 {
			t.PeersConnected = 0
		}
		if i == 4 {
			meta = 0
			t.Estimate = size
			t.TotalSize = 0
			t.HaveValid = 0
			left = 0
		}
		if i == 8 {
			t.Error = 3
		}
		t.Left = &left
		t.Meta = &meta
		if status == 4 {
			t.RateDownload = 2345678
		}
		if status != 3 && i != 0 {
			t.RateUpload = int64(250000 + i*9800)
			t.PeersConnected = 3
			t.UploadedEver = size / 4
		}
		d.Rows = append(d.Rows, t)
	}
	return d
}
func (p *panel) handler(addr string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Host != addr || r.Method != "GET" || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+addr {
			http.Error(w, "Forbidden", 403)
			return
		}
		switch r.URL.Path {
		case "/stats":
			if r.Header.Get("X-Panel") != "1" || ((p.client != nil || p.token != "") && (p.token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+p.token)) != 1)) {
				http.Error(w, "Forbidden", 403)
				return
			}
			index := r.URL.Query().Get("box")
			if len(p.boxes) > 0 && index == "" {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(p.fleetStats(r.Context()))
				return
			}
			target, err := p.detail(index)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			d, e := target.data()
			if e != nil {
				http.Error(w, "Transmission unavailable", 502)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(d)
		case "/", "/app.js", "/style.css":
			name := r.URL.Path
			if name == "/" {
				name = "/index.html"
			}
			b, _ := assets.ReadFile("dashboard" + name)
			w.Header().Set("Content-Type", map[string]string{"/index.html": "text/html; charset=utf-8", "/app.js": "application/javascript", "/style.css": "text/css"}[name])
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}
}
func dashboard(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	private := fs.Bool("private", false, "")
	dir := fs.String("history-dir", "", "")
	fleet := fs.String("fleet", "", "")
	demoFleet := fs.Bool("demo-fleet", false, "")
	demo := fs.Bool("demo", false, "")
	file := fs.String("feed", "", "")
	reserve := fs.String("reserve-gib", "", "")
	capacity := fs.String("capacity-gib", "0", "")
	port := fs.String("port", "8080", "")
	if parseOnce(fs, args) != nil || fs.NArg() != 0 {
		return errors.New("invalid dashboard arguments, see --help")
	}
	n, e := strconv.ParseUint(*port, 10, 16)
	if e != nil {
		return errors.New("invalid port")
	}
	p := &panel{file: *file, private: *private}
	if *demoFleet || fs.Lookup("fleet").Value.(*singleValue).seen {
		if *demo || *reserve != "" || *capacity != "0" || (*demoFleet && (*fleet != "" || *file != "" || *dir != "")) {
			return errors.New("fleet uses per-box settings; do not combine modes")
		}
		if *demoFleet {
			for i, id := range []string{"cedar", "harbor", "summit"} {
				p.boxes = append(p.boxes, box{id, &panel{private: *private, demoVariant: i}})
			}
		} else if err := p.setupFleet(*fleet, *dir); err != nil {
			return err
		}
	} else if *demo {
		if *dir != "" || *file != "" || *reserve != "" || *capacity != "0" {
			return errors.New("demo uses synthetic settings")
		}
	} else {
		a, e1 := strconv.ParseUint(*reserve, 10, 33)
		b, e2 := strconv.ParseUint(*capacity, 10, 33)
		if e1 != nil || e2 != nil {
			return errors.New("provide --reserve-gib and optional --capacity-gib in whole GiB")
		}
		if err := p.openHistory(*dir); err != nil {
			return err
		}
		p.token = rand.Text()
		p.reserve = int64(a) * gib
		p.capacity = int64(b) * gib
		var err error
		p.client, err = connect(endpoint())
		if err != nil {
			return err
		}
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", n))
	if err != nil {
		return err
	}
	defer l.Close()
	addr := l.Addr().String()
	link := "http://" + addr + "/"
	if p.token != "" {
		link += "#" + p.token
	}
	if _, err := fmt.Fprintln(stdout, link); err != nil {
		return err
	}
	workers := p.boxes
	if len(workers) == 0 {
		workers = []box{{panel: p}}
	}
	workerCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	for _, b := range workers {
		if b.panel.client == nil {
			continue
		}
		b.panel.ctx = workerCtx
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for workerCtx.Err() == nil {
				_, _ = b.panel.data()
				select {
				case <-workerCtx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	server := &http.Server{Handler: p.handler(addr), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, WriteTimeout: 90 * time.Second}
	stopServer := context.AfterFunc(ctx, func() { server.Close() })
	defer stopServer()
	err = server.Serve(l)
	if errors.Is(err, http.ErrServerClosed) && ctx.Err() != nil {
		return nil
	}
	return err
}
