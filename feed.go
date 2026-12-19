package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

func openFeed(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("expected regular snapshot file")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|nonblock, 0)
	if err != nil {
		return nil, err
	}
	if info, err = f.Stat(); err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("expected regular snapshot file")
	}
	return f, nil
}

// encoding/json normally matches field names case-insensitively and lets
// later keys overwrite earlier ones. Never allow that for selection inputs.
func readFields(dec *json.Decoder, fields map[string]any) error {
	token, e := dec.Token()
	if e != nil || token != json.Delim('{') {
		return errors.New("expected object")
	}
	seen := map[string]bool{}
	for dec.More() {
		token, e = dec.Token()
		if e != nil {
			return e
		}
		key, ok := token.(string)
		if !ok {
			return errors.New("invalid object key")
		}
		var skip json.RawMessage
		var dst any = &skip
		for name, target := range fields {
			if strings.EqualFold(key, name) {
				if key != name || seen[key] {
					return errors.New("ambiguous snapshot key")
				}
				seen[key] = true
				dst = target
				break
			}
		}
		if err := dec.Decode(dst); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func (s *snapshot) UnmarshalJSON(data []byte) error {
	var out snapshot
	var stats json.RawMessage
	if err := readFields(json.NewDecoder(bytes.NewReader(data)), map[string]any{"stats": &stats, "rows": &out.Rows}); err != nil {
		return err
	}
	if err := readFields(json.NewDecoder(bytes.NewReader(stats)), map[string]any{"scrape_time": &out.Stats.Time}); err != nil {
		return err
	}
	*s = out
	return nil
}

func (r *feedRow) UnmarshalJSON(data []byte) error {
	var out feedRow
	if err := readFields(json.NewDecoder(bytes.NewReader(data)), map[string]any{"btih": &out.Hash, "data_size_gb": &out.Size, "live_seeders": &out.Seeds}); err != nil {
		return err
	}
	*r = out
	return nil
}
