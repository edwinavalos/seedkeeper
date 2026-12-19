package main

import (
	"errors"
	"math"
)

// Keep observations separate from assumptions about swarm availability.
// A torrent at 100% of wanted files may still be missing unselected files.
func (t *transfer) assess() {
	t.Issues = nil
	t.Pending = nil
	t.Replica = false
	if n, err := pendingBytes(t.torrent, t.Estimate); err == nil {
		t.Pending = &n
	}
	if t.Error != 0 {
		t.Issues = append(t.Issues, "Client error")
	}
	if t.Meta != nil && *t.Meta < 1 {
		t.Issues = append(t.Issues, "Awaiting metadata")
	}
	if t.Pending == nil {
		t.Issues = append(t.Issues, "Unknown remaining size")
	}
	if t.Status == 4 && t.PeersConnected == 0 && (t.Pending == nil || *t.Pending > 0) {
		t.Issues = append(t.Issues, "No connected peers")
	}
	full := t.Meta != nil && *t.Meta == 1 && t.Left != nil && *t.Left == 0 && t.TotalSize > 0 && t.HaveValid >= t.TotalSize
	t.Replica = full && t.Status == 6 && t.Error == 0
	if t.Seeds != nil && *t.Seeds <= 5 && !t.Replica {
		if *t.Seeds == 0 {
			t.Issues = append(t.Issues, "Zero reported seeds")
		} else {
			t.Issues = append(t.Issues, "Scarce · no full seed here")
		}
	}
}

type impact struct {
	Copies int
	Bytes  int64
}
type totals struct {
	Attention, Errors, Metadata, Unknown, Disconnected, Scarce int
	KnownBytes, EstimatedBytes                                 int64
	Estimates                                                  int
	Zero, Critical, Endangered                                 impact
}

func (d *overview) summarize() error {
	// The UI also sums across bands. Guard the combined totals before
	// incrementing any of their nonnegative components.
	var pending, replicas int64
	d.Summary = totals{}
	s := &d.Summary
	for i := range d.Rows {
		t := &d.Rows[i]
		t.assess()
		if len(t.Issues) > 0 {
			s.Attention++
		}
		if t.Error != 0 {
			s.Errors++
		}
		if t.Meta != nil && *t.Meta < 1 {
			s.Metadata++
		}
		if t.Status == 4 && t.PeersConnected == 0 && (t.Pending == nil || *t.Pending > 0) {
			s.Disconnected++
		}
		if t.Pending != nil {
			if *t.Pending > math.MaxInt64-pending {
				return errors.New("pending bytes exceed accounting range")
			}
			pending += *t.Pending
		}
		if t.Pending == nil {
			s.Unknown++
		} else if *t.Meta == 1 {
			s.KnownBytes += *t.Pending
		} else {
			s.EstimatedBytes += *t.Pending
			s.Estimates++
		}
		if t.Seeds == nil || *t.Seeds > 5 {
			continue
		}
		if !t.Replica {
			s.Scarce++
			continue
		}
		band := &s.Endangered
		if *t.Seeds == 0 {
			band = &s.Zero
		} else if *t.Seeds <= 2 {
			band = &s.Critical
		}
		if t.TotalSize > math.MaxInt64-replicas {
			return errors.New("replica bytes exceed accounting range")
		}
		replicas += t.TotalSize
		band.Copies++
		band.Bytes += t.TotalSize
	}
	return nil
}
