package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

const help = `Seedkeeper — choose scarce torrents for Transmission
  seedkeeper dashboard --demo-fleet [--private] [--port 8080]
  seedkeeper dashboard --fleet FILE [--feed FILE] [--history-dir DIR] [--private] [--port 8080]
  seedkeeper plan|apply FILE --fleet CONFIG --box ID [--max-seeders N]
  seedkeeper dashboard --demo [--private] [--port 8080]
  seedkeeper dashboard --reserve-gib N [--feed FILE] [--capacity-gib N] [--history-dir DIR] [--private] [--port 8080]
  seedkeeper demo
  seedkeeper plan FILE --reserve-gib N [--max-seeders N]
  seedkeeper apply FILE --reserve-gib N [--max-seeders N] [--start]

demo is offline. plan reads inventory. apply stages paused unless --start.
FILE is a local ATor-style JSON snapshot at most 18 hours old.
Use whole nonnegative GiB. Default maximum seeders: 2. Zero seeds excluded.
SEEDKEEPER_RPC defaults to http://127.0.0.1:9091/transmission/rpc
Optional Basic auth: SEEDKEEPER_USER and SEEDKEEPER_PASSWORD.
See AGENTS.md for JSON output, support boundaries and recovery.`

func run(args []string) (report, error) {
	if len(args) == 1 && args[0] == "demo" {
		h := strings.Repeat("a", 40)
		return plan(map[string]item{h: {Hash: h, Seeds: 1, Bytes: gib}}, nil, 3*gib, gib, 2, "demo")
	}
	if len(args) < 3 || (args[0] != "plan" && args[0] != "apply") {
		return report{}, errors.New("usage: see seedkeeper --help")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fleet := fs.String("fleet", "", "")
	box := fs.String("box", "", "")
	reserveText := fs.String("reserve-gib", "", "")
	limitText := fs.String("max-seeders", "2", "")
	start := fs.Bool("start", false, "")
	parseErr := parseOnce(fs, args[2:])
	reserve, rerr := strconv.ParseUint(*reserveText, 10, 33)
	limit, lerr := strconv.ParseUint(*limitText, 10, 31)
	fleetMode := fs.Lookup("fleet").Value.(*singleValue).seen || fs.Lookup("box").Value.(*singleValue).seen
	if fleetMode && (*fleet == "" || *box == "" || fs.Lookup("reserve-gib").Value.(*singleValue).seen) {
		return report{}, errors.New("specify --fleet and --box together, using the configured reserve")
	}
	if parseErr != nil || fs.NArg() != 0 || (!fleetMode && rerr != nil) || lerr != nil || (*start && args[0] != "apply") {
		return report{}, errors.New("invalid flags or missing --reserve-gib, see --help")
	}
	f, err := openFeed(args[1])
	if err != nil {
		return report{}, errors.New("cannot read snapshot file")
	}
	defer f.Close()
	var s snapshot
	if !readJSON(f, &s, 64<<20) {
		return report{}, errors.New("invalid snapshot JSON, field types or size over 64 MiB")
	}
	rows, err := catalog(s, time.Now())
	if err != nil {
		return report{}, err
	}
	var c *client
	if fleetMode {
		boxes, e := loadFleet(*fleet)
		if e != nil {
			return report{}, e
		}
		for _, b := range boxes {
			if b.ID == *box {
				c, err = b.connect()
				reserve = *b.Reserve
				break
			}
		}
		if err != nil {
			return report{}, err
		}
		if c == nil {
			return report{}, errors.New("unknown fleet box")
		}
		// Resolve locally, without requiring credentials or RPC URLs for other boxes.
		for _, other := range boxes {
			if other.ID != *box {
				if peer, e := other.connect(); e == nil && peer.endpoint == c.endpoint {
					return report{}, errors.New("duplicate fleet RPC endpoint")
				}
			}
		}
	} else {
		c, err = connect(endpoint())
	}
	if err != nil {
		return report{}, err
	}
	return c.execute(rows, int64(reserve)*gib, int(limit), args[0] == "apply", *start)
}
func endpoint() string {
	endpoint := os.Getenv("SEEDKEEPER_RPC")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:9091/transmission/rpc"
	}
	return endpoint
}
func readJSON(r io.Reader, out any, limit int64) bool {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	return err == nil && int64(len(data)) <= limit && json.Unmarshal(data, out) == nil
}

func main() {
	os.Exit(cli(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func cli(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if (len(args) == 1 || (len(args) == 2 && (args[0] == "dashboard" || args[0] == "plan" || args[0] == "apply"))) && (args[len(args)-1] == "--help" || args[len(args)-1] == "-h") {
		fmt.Fprintln(stdout, help)
		return 0
	}
	if len(args) > 0 && args[0] == "dashboard" {
		if err := dashboard(ctx, args[1:], stdout); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	p, err := run(args)
	if err != nil {
		failure := map[string]any{"error": err.Error(), "write_state": "none"}
		if len(p.Selected) > 0 {
			failure["write_state"] = "unknown"
			failure["attempted"] = p.Selected
		}
		json.NewEncoder(stderr).Encode(failure)
		return 1
	}
	if json.NewEncoder(stdout).Encode(p) != nil {
		return 1
	}
	return 0
}

// Keep flag's normal syntax, but reject contradictory or repeated directives.
type singleValue struct {
	flag.Value
	seen bool
}

func (s *singleValue) Set(text string) error {
	if s.seen {
		return errors.New("repeated option")
	}
	s.seen = true
	return s.Value.Set(text)
}
func (s *singleValue) IsBoolFlag() bool {
	b, ok := s.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}
func parseOnce(fs *flag.FlagSet, args []string) error {
	fs.VisitAll(func(f *flag.Flag) { f.Value = &singleValue{Value: f.Value} })
	return fs.Parse(args)
}
