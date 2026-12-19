package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAssessment(t *testing.T) {
	d := example()
	d.summarize()
	s := d.Summary
	if s.Attention != 5 || s.Scarce != 4 || s.Metadata != 1 || s.Errors != 1 || s.Disconnected != 1 || s.EstimatedBytes != 32*gib || s.Critical.Copies != 2 || s.Endangered.Copies != 1 {
		t.Fatal(s)
	}
	// Having every selected file isn't sufficient for a complete replica.
	r := d.Rows[1]
	r.HaveValid--
	r.assess()
	if r.Replica || len(r.Issues) == 0 {
		t.Fatal(r)
	}
	r.HaveValid++
	r.Seeds = ptr(0)
	r.assess()
	zero := overview{Rows: []transfer{r}}
	zero.summarize()
	if zero.Summary.Zero.Copies != 1 || zero.Summary.Zero.Bytes != r.TotalSize {
		t.Fatal("zero-seed copy misclassified")
	}
	if !r.Replica || len(r.Issues) != 0 {
		t.Fatal(r)
	}
	r.Error = 3
	r.assess()
	if r.Replica {
		t.Fatal("client error counted as active replica")
	}
	r = d.Rows[4]
	r.Estimate = 0
	r.assess()
	if r.Pending != nil || len(r.Issues) < 2 {
		t.Fatal(r)
	}
}
func TestPrivateMode(t *testing.T) {
	p := panel{private: true}
	d, err := p.data()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "Coastal sound") || !d.Private {
		t.Fatal("private name leaked")
	}
	for _, r := range d.Rows {
		if !strings.HasPrefix(r.Name, "Torrent ") || r.Hash != "" || r.Alias != r.Name {
			t.Fatal("alias missing")
		}
	}
	p.last.Updated = time.Time{}
	next, _ := p.data()
	if next.Rows[0].Name != d.Rows[0].Name {
		t.Fatal("alias changed during session")
	}
}
func TestHistory(t *testing.T) {
	var p panel
	dir := t.TempDir()
	if e := p.openHistory(dir); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Truncate(interval)
	d := overview{Updated: now.Add(-retention), Free: 200, Rows: []transfer{{Name: "private name"}}}
	p.record(&d)
	if d.History[0].Copies != nil || d.History[0].Scarce != nil {
		t.Fatal("missing snapshot became a zero count")
	}
	d.Updated = now.Add(-interval)
	p.record(&d)
	d.Updated = now
	d.Snapshot = &now
	d.Summary.Critical.Copies = 1
	p.record(&d)
	if len(d.History) != 2 || *d.History[1].Copies != 1 {
		t.Fatal(d.History)
	}
	d.Free = 100
	p.record(&d)
	if len(d.History) != 2 || d.History[1].Free != 100 {
		t.Fatal(d.History)
	}
	b, err := os.ReadFile(p.path)
	if err != nil || strings.Contains(string(b), "private name") {
		t.Fatal("aggregate storage failed")
	}
	var restart panel
	if err := restart.openHistory(dir); err != nil || len(restart.points) != 2 {
		t.Fatal(err, restart.points)
	}
}
func TestHistoryRejectsUnrelatedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seedkeeper-trends-v1.json")
	if err := os.WriteFile(path, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if new(panel).openHistory(dir) == nil {
		t.Fatal("accepted unrelated file")
	}
}
