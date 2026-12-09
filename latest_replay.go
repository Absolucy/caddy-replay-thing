package latestreplay

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

func init() {
	caddy.RegisterModule(MatchLatestReplay{})
}

// MatchLatestReplay matches requests for the replay-NNNN.replay file
// with the highest NNNN in its directory.
type MatchLatestReplay struct {
	// Root directory to resolve request paths against.
	// Defaults to {http.vars.root}, or "." if unset.
	Root string `json:"root,omitempty"`
}

func (MatchLatestReplay) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "http.matchers.latest_replay",
		New: func() caddy.Module { return new(MatchLatestReplay) },
	}
}

// UnmarshalCaddyfile parses:
//
//	latest_replay [root]
func (m *MatchLatestReplay) UnmarshalCaddyfile(d *caddyfile.Dispenser) error {
	for d.Next() {
		if d.NextArg() {
			m.Root = d.Val()
			if d.NextArg() {
				return d.ArgErr()
			}
		}
		if d.NextBlock(0) {
			return d.Err("unexpected block")
		}
	}
	return nil
}

func (m MatchLatestReplay) MatchWithError(r *http.Request) (bool, error) {
	root := m.Root
	if root == "" {
		root = "{http.vars.root}"
	}
	if repl, ok := r.Context().Value(caddy.ReplacerCtxKey).(*caddy.Replacer); ok {
		root = repl.ReplaceAll(root, ".")
	}

	fullPath := caddyhttp.SanitizedPathJoin(root, r.URL.Path)
	reqNum, ok := parseReplayNum(filepath.Base(fullPath))
	if !ok {
		return false, nil
	}

	entries, err := os.ReadDir(filepath.Dir(fullPath))
	if err != nil {
		return false, nil
	}

	matched := false
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if n, ok := parseReplayNum(e.Name()); ok {
			if n > reqNum {
				return false, nil
			}
			if n == reqNum {
				matched = true
			}
		}
	}
	return matched, nil
}

func parseReplayNum(name string) (uint64, bool) {
	s, ok := strings.CutPrefix(name, "replay-")
	if !ok {
		return 0, false
	}
	s, ok = strings.CutSuffix(s, ".replay")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

var (
	_ caddyhttp.RequestMatcherWithError = (*MatchLatestReplay)(nil)
	_ caddyfile.Unmarshaler             = (*MatchLatestReplay)(nil)
)
