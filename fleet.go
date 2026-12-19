package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type boxConfig struct {
	ID                string
	Reserve, Capacity *uint64
}

func (b *boxConfig) UnmarshalJSON(data []byte) error {
	return readFields(json.NewDecoder(bytes.NewReader(data)), map[string]any{
		"id": &b.ID, "reserve_gib": &b.Reserve, "capacity_gib": &b.Capacity,
	})
}

var boxID = regexp.MustCompile("^[a-z][a-z0-9_]{0,31}$")

func loadFleet(path string) ([]boxConfig, error) {
	f, e := openFeed(path)
	if e != nil {
		return nil, errors.New("cannot open fleet file")
	}
	defer f.Close()
	var boxes []boxConfig
	if !readJSON(f, &boxes, 1<<20) || len(boxes) < 1 || len(boxes) > 32 {
		return nil, errors.New("expected a fleet array of 1 to 32 boxes")
	}
	seen := map[string]bool{}
	for i, b := range boxes {
		if !boxID.MatchString(b.ID) || seen[b.ID] || b.Reserve == nil || *b.Reserve >= 1<<33 || b.Capacity != nil && (*b.Capacity >= 1<<33 || *b.Capacity <= *b.Reserve) {
			return nil, fmt.Errorf("invalid or duplicate fleet entry %d", i+1)
		}
		seen[b.ID] = true
	}
	return boxes, nil
}

func (b boxConfig) connect() (*client, error) {
	prefix := "SEEDKEEPER_" + strings.ToUpper(b.ID) + "_"
	raw := os.Getenv(prefix + "RPC")
	if raw == "" {
		return nil, fmt.Errorf("missing %sRPC", prefix)
	}
	c, e := connect(raw)
	if e != nil {
		return nil, fmt.Errorf("invalid %sRPC", prefix)
	}
	c.prefix = prefix
	return c, nil
}

type box struct {
	id    string
	panel *panel
}

func (p *panel) setupFleet(path, dir string) error {
	configs, err := loadFleet(path)
	if err != nil {
		return err
	}
	shared := &sharedFeed{}
	seen := map[string]bool{}
	for _, b := range configs {
		c, err := b.connect()
		if err != nil {
			return err
		}
		if seen[c.endpoint] {
			return errors.New("duplicate fleet RPC endpoint")
		}
		seen[c.endpoint] = true
		child := &panel{shared: shared, client: c, private: p.private, file: p.file, reserve: int64(*b.Reserve) * gib}
		if b.Capacity != nil {
			child.capacity = int64(*b.Capacity) * gib
		}
		if dir != "" {
			if err := child.openHistory(filepath.Join(dir, b.ID)); err != nil {
				return err
			}
		}
		p.boxes = append(p.boxes, box{b.ID, child})
	}
	p.token = rand.Text()
	return nil
}

type boxStats struct {
	ID                                      string
	Online                                  bool
	Free, Capacity, Reserve                 int64
	Margin                                  *int64
	Torrents, Seeding, Attention, FullSeeds int
	Down, Up                                int64
	Updated                                 time.Time
	Snapshot                                bool
	Matched                                 int
	SaveFailed                              bool
}
type fleetStats struct {
	Boxes                           []boxStats
	Demo                            bool
	UniqueTorrents, UniqueFullSeeds int
}

// Overview requests can expire before RPC completes. Share one outstanding
// read per box so repeated refreshes cannot queue behind a slow connection.
type fleetRead struct {
	done chan struct{}
	data overview
	err  error
}

func (p *panel) startFleetRead() *fleetRead {
	p.flightMu.Lock()
	defer p.flightMu.Unlock()
	if p.flight != nil {
		return p.flight
	}
	r := &fleetRead{done: make(chan struct{})}
	p.flight = r
	go func() {
		r.data, r.err = p.data()
		p.flightMu.Lock()
		p.flight = nil
		close(r.done)
		p.flightMu.Unlock()
	}()
	return r
}

func (p *panel) fleetStats(ctx context.Context) fleetStats {
	result := fleetStats{Boxes: make([]boxStats, len(p.boxes)), Demo: p.token == ""}
	type reading struct {
		index int
		data  overview
		err   error
	}
	deadline, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	ch := make(chan reading, len(p.boxes))
	for i, b := range p.boxes {
		id := b.id
		if p.private {
			id = fmt.Sprintf("Box %02d", i+1)
		}
		result.Boxes[i].ID = id
		r := b.panel.startFleetRead()
		go func() {
			select {
			case <-deadline.Done():
			case <-r.done:
				ch <- reading{i, r.data, r.err}
			}
		}()
	}
	hashes := map[string]bool{}
	replicas := map[string]bool{}

	for range p.boxes {
		select {
		case <-deadline.Done():
			return result
		case r := <-ch:
			if r.err != nil {
				continue
			}
			d := r.data
			s := &result.Boxes[r.index]
			s.Online = true
			s.Free = d.Free
			s.Capacity = d.Capacity
			s.Reserve = d.Reserve
			s.Margin = d.Margin
			s.Torrents = len(d.Rows)
			s.Attention = d.Summary.Attention
			s.Updated = d.Updated
			s.Snapshot = d.Snapshot != nil
			s.SaveFailed = d.SaveFailed
			for i, t := range d.Rows {
				if t.Seeds != nil {
					s.Matched++
				}
				s.Down += t.RateDownload
				s.Up += t.RateUpload
				if t.Status == 6 {
					s.Seeding++
				}
				h := d.identities[i]
				if !hashPattern.MatchString(h) {
					continue
				}
				hashes[h] = true
				if t.Replica {
					replicas[h] = true
					s.FullSeeds++
				}
			}
			result.UniqueTorrents = len(hashes)
			result.UniqueFullSeeds = len(replicas)
		}
	}
	return result
}

func (p *panel) detail(index string) (*panel, error) {
	if len(p.boxes) == 0 && index == "" {
		return p, nil
	}
	i, e := strconv.Atoi(index)
	if e != nil || i < 0 || i >= len(p.boxes) {
		return nil, errors.New("unknown box")
	}
	return p.boxes[i].panel, nil
}

// All boxes use the same immutable snapshot for a refresh cycle.
type sharedFeed struct {
	mu             sync.Mutex
	checked, stamp time.Time
	rows           map[string]item
}

func (f *sharedFeed) load(path string) (map[string]item, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Since(f.checked) < 15*time.Second && (f.rows == nil || time.Since(f.stamp) <= 18*time.Hour) {
		return f.rows, f.stamp
	}
	f.checked = time.Now()
	f.rows = nil
	file, err := openFeed(path)
	if err != nil {
		return nil, time.Time{}
	}
	defer file.Close()
	var snapshot snapshot
	if !readJSON(file, &snapshot, 64<<20) {
		return nil, time.Time{}
	}
	f.rows, _ = catalog(snapshot, time.Now())
	f.stamp = snapshot.Stats.Time
	return f.rows, f.stamp
}
