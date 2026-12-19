package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const interval = 15 * time.Minute
const retention = 7 * 24 * time.Hour

// Only aggregate measurements are kept. Missing feed readings are gaps, not zeroes.
type point struct {
	At     time.Time
	Free   int64
	Margin *int64
	Copies *int
	Scarce *int
}
type history struct {
	Version int
	Points  []point
}

func sample(d overview) point {
	p := point{At: d.Updated.UTC(), Free: d.Free, Margin: d.Margin}
	if d.Snapshot != nil {
		copies := d.Summary.Zero.Copies + d.Summary.Critical.Copies + d.Summary.Endangered.Copies
		scarce := d.Counts[1] + d.Counts[2]
		p.Copies = &copies
		p.Scarce = &scarce
	}
	return p
}

func (p *panel) openHistory(dir string) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	p.path = filepath.Join(dir, "seedkeeper-trends-v1.json")
	info, e := os.Lstat(p.path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil || !info.Mode().IsRegular() {
		return errors.New("expected a regular history file")
	}
	f, e := os.Open(p.path)
	if e != nil {
		return e
	}
	defer f.Close()
	var h history
	if !readJSON(f, &h, 1<<20) || h.Version != 1 || h.Points == nil || len(h.Points) > int(retention/interval)+1 {
		return errors.New("invalid Seedkeeper history file")
	}
	for i, v := range h.Points {
		if v.At.IsZero() || v.At.After(time.Now()) || v.Free < 0 || i > 0 && !v.At.After(h.Points[i-1].At) {
			return errors.New("invalid history sample")
		}
	}
	p.points = h.Points
	return nil
}
func (p *panel) saveHistory() error {
	f, e := os.CreateTemp(filepath.Dir(p.path), ".seedkeeper-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(history{1, p.points})
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), p.path)
}
func (p *panel) record(d *overview) {
	now := sample(*d)
	if d.Demo {
		// Synthetic trend ends at the actual demo measurements.
		for i := 96; i > 0; i-- {
			copies := max(0, *now.Copies-i/40)
			scarce := *now.Scarce + i/3
			margin := *now.Margin + int64(i/6)*gib
			d.History = append(d.History, point{now.At.Add(-time.Duration(i) * interval), now.Free + int64(i)*gib, &margin, &copies, &scarce})
		}
		d.History = append(d.History, now)
		return
	}
	// A wall clock correction can put samples in the future. Replace the
	// affected tail before saving so the next startup sees ordered history.
	changed := false
	for len(p.points) > 0 && p.points[len(p.points)-1].At.After(now.At) {
		changed = true
		p.points = p.points[:len(p.points)-1]
	}
	for len(p.points) > 0 && now.At.Sub(p.points[0].At) >= retention {
		p.points = p.points[1:]
	}
	if len(p.points) == 0 || !now.At.Truncate(interval).Equal(p.points[len(p.points)-1].At.Truncate(interval)) {
		p.points = append(p.points, now)
		changed = true
	}
	if changed && p.path != "" {
		p.saveFailed = p.saveHistory() != nil
	}
	d.SaveFailed = p.saveFailed
	d.History = append([]point(nil), p.points...)
	d.History[len(d.History)-1] = now
}
