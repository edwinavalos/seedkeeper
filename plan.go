package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

const gib = 1 << 30

var hashPattern = regexp.MustCompile("^[a-fA-F0-9]{40}$")

type snapshot struct {
	Stats struct {
		Time time.Time `json:"scrape_time"`
	} `json:"stats"`
	Rows []feedRow `json:"rows"`
}
type feedRow struct {
	Hash  string   `json:"btih"`
	Size  *float64 `json:"data_size_gb"`
	Seeds *int     `json:"live_seeders"`
}
type item struct {
	Hash   string `json:"btih"`
	Seeds  int    `json:"seeders"`
	Bytes  int64  `json:"estimated_bytes"`
	Result string `json:"result,omitempty"`
}
type report struct {
	Selected  []item `json:"selected"`
	Remaining int64  `json:"remaining_bytes"`
}
type torrent struct {
	Hash string   `json:"hashString"`
	Meta *float64 `json:"metadataPercentComplete"`
	Left *int64   `json:"leftUntilDone"`
}

func catalog(s snapshot, now time.Time) (map[string]item, error) {
	if age := now.Sub(s.Stats.Time); age < 0 || age > 18*time.Hour || s.Rows == nil {
		return nil, errors.New("missing rows or invalid snapshot age (expected 0 to 18 hours)")
	}
	rows := map[string]item{}
	for i, r := range s.Rows {
		h := strings.ToLower(r.Hash)
		if _, exists := rows[h]; exists || !hashPattern.MatchString(h) || r.Size == nil || *r.Size < 0 || *r.Size >= gib || r.Seeds == nil || *r.Seeds < 0 {
			return nil, fmt.Errorf("invalid or duplicate row at index %d", i)
		}
		var size int64
		if *r.Size > 0 {
			size = int64(math.Ceil((*r.Size + .01) * 1.01 * gib))
		}
		rows[h] = item{Hash: h, Seeds: *r.Seeds, Bytes: size}
	}
	return rows, nil
}

// pendingBytes is shared by the planner and dashboard. An unresolved magnet
// needs a usable snapshot estimate even when the client reports zero left.
func pendingBytes(t torrent, estimate int64) (int64, error) {
	if t.Meta == nil || *t.Meta < 0 || *t.Meta > 1 || t.Left == nil || *t.Left < 0 {
		return 0, errors.New("invalid Transmission inventory")
	}
	if *t.Meta == 1 {
		return *t.Left, nil
	}
	if estimate <= 0 {
		return 0, errors.New("pending magnet has no usable snapshot size")
	}
	return max(*t.Left, estimate), nil
}

func plan(rows map[string]item, inv []torrent, free, reserve int64, limit int, salt string) (report, error) {
	p := report{Selected: []item{}, Remaining: free - reserve}
	seen := map[string]bool{}
	for _, t := range inv {
		h := strings.ToLower(t.Hash)
		if !hashPattern.MatchString(h) || seen[h] {
			return report{}, errors.New("invalid Transmission inventory")
		}
		seen[h] = true
		cost, err := pendingBytes(t, rows[h].Bytes)
		if err != nil {
			return report{}, err
		}
		if p.Remaining < math.MinInt64+cost {
			return report{}, errors.New("inventory exceeds accounting range")
		}
		p.Remaining -= cost
	}
	choices := []item{}
	ties := map[string]string{}
	for h, r := range rows {
		if !seen[h] && r.Seeds > 0 && r.Seeds <= limit && r.Bytes > 0 {
			choices = append(choices, r)
			// Spread equal-priority choices across endpoints while keeping previews repeatable.
			ties[h] = fmt.Sprintf("%x", sha256.Sum256([]byte(salt+h)))
		}
	}
	sort.Slice(choices, func(i, j int) bool {
		a, b := choices[i], choices[j]
		if a.Seeds != b.Seeds {
			return a.Seeds < b.Seeds
		}
		return ties[a.Hash] < ties[b.Hash]
	})
	for _, r := range choices {
		if r.Bytes <= p.Remaining {
			p.Selected = append(p.Selected, r)
			p.Remaining -= r.Bytes
		}
	}
	return p, nil
}
