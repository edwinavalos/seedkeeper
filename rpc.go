package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type client struct {
	prefix            string
	endpoint, session string
	http              *http.Client
}

func connect(raw string) (*client, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid RPC URL, omit credentials, query and fragment")
	}
	h := u.Hostname()
	if u.Scheme != "https" && !(u.Scheme == "http" && (h == "localhost" || h == "127.0.0.1" || h == "::1")) {
		return nil, errors.New("remote RPC requires HTTPS")
	}
	if u.Path == "" {
		u.Path = "/transmission/rpc"
	}
	return &client{prefix: "SEEDKEEPER_", endpoint: u.String(), http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *client) call(method string, args map[string]any, out any) error {
	return c.callContext(context.Background(), method, args, out)
}
func (c *client) callContext(ctx context.Context, method string, args map[string]any, out any) error {
	const key = "X-Transmission-Session-Id"
	body, err := json.Marshal(map[string]any{"method": method, "arguments": args})
	if err != nil {
		return err
	}
	for range 2 {
		req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint, bytes.NewReader(body))
		if err != nil {
			return errors.New("invalid RPC endpoint")
		}
		req.Header.Set("Content-Type", "application/json")
		if c.session != "" {
			req.Header.Set(key, c.session)
		}
		if pw, ok := os.LookupEnv(c.prefix + "PASSWORD"); ok {
			req.SetBasicAuth(os.Getenv(c.prefix+"USER"), pw)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("%s connection failed, check URL, TLS and network", method)
		}
		if resp.StatusCode == 409 && resp.Header.Get(key) != "" {
			resp.Body.Close()
			c.session = resp.Header.Get(key)
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("%s HTTP %d", method, resp.StatusCode)
		}
		reply := struct {
			Result    string
			Arguments json.RawMessage
		}{}
		if !readJSON(resp.Body, &reply, 16<<20) || reply.Result != "success" || json.Unmarshal(reply.Arguments, out) != nil {
			return fmt.Errorf("%s failed or malformed response", method)
		}
		return nil
	}
	return errors.New("session negotiation failed")
}

func (c *client) execute(rows map[string]item, reserve int64, limit int, apply, start bool) (report, error) {
	var inv struct{ Torrents []torrent }
	var disk struct {
		Free *int64 `json:"download-dir-free-space"`
	}
	if err := c.call("torrent-get", map[string]any{"fields": []string{"hashString", "metadataPercentComplete", "leftUntilDone"}}, &inv); err != nil {
		return report{}, err
	}
	if err := c.call("session-get", map[string]any{}, &disk); err != nil {
		return report{}, err
	}
	if disk.Free == nil || *disk.Free < 0 || inv.Torrents == nil {
		return report{}, errors.New("missing inventory or free space")
	}
	p, err := plan(rows, inv.Torrents, *disk.Free, reserve, limit, c.endpoint+"|"+os.Getenv("SEEDKEEPER_INSTANCE"))
	if err != nil || !apply {
		return p, err
	}
	for i := range p.Selected {
		r := &p.Selected[i]
		r.Result = "unknown"
		var reply struct {
			Added     *torrent `json:"torrent-added"`
			Duplicate *torrent `json:"torrent-duplicate"`
		}
		if err := c.call("torrent-add", map[string]any{"filename": "magnet:?xt=urn:btih:" + r.Hash, "paused": !start}, &reply); err != nil {
			return report{Selected: p.Selected[:i+1]}, err
		}
		switch {
		case reply.Duplicate != nil && strings.EqualFold(reply.Duplicate.Hash, r.Hash):
			r.Result = "duplicate"
		case reply.Added != nil && strings.EqualFold(reply.Added.Hash, r.Hash):
			r.Result = "paused"
			if start {
				r.Result = "requested"
			}
		default:
			return report{Selected: p.Selected[:i+1]}, errors.New("unexpected torrent-add response")
		}
	}
	return p, nil
}
