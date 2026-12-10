package latestreplay

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

func init() {
	caddy.RegisterModule(MatchLatestReplay{})
}

// MatchLatestReplay matches requests for the round-NNNN.replay file
// with the highest NNNN in its upstream directory listing.
type MatchLatestReplay struct {
	Upstream string `json:"upstream"`

	upstream *url.URL
}

var indexClient = &http.Client{Timeout: 10 * time.Second}

const indexCacheTTL = 5 * time.Second

type cachedIndex struct {
	highest   uint64
	found     bool
	fetchedAt time.Time
}

var (
	indexCacheMu sync.Mutex
	indexCache   = map[string]cachedIndex{}
)

func (MatchLatestReplay) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "http.matchers.latest_replay",
		New: func() caddy.Module { return new(MatchLatestReplay) },
	}
}

// UnmarshalCaddyfile parses:
//
//	latest_replay <upstream>
func (m *MatchLatestReplay) UnmarshalCaddyfile(d *caddyfile.Dispenser) error {
	for d.Next() {
		if !d.NextArg() {
			return d.ArgErr()
		}
		m.Upstream = d.Val()
		if d.NextArg() {
			return d.ArgErr()
		}
		if d.NextBlock(0) {
			return d.Err("unexpected block")
		}
	}
	return nil
}

func (m *MatchLatestReplay) Provision(caddy.Context) error {
	if m.Upstream == "" {
		return fmt.Errorf("latest_replay: upstream is required")
	}
	u, err := url.Parse(m.Upstream)
	if err != nil {
		return fmt.Errorf("latest_replay: bad upstream %q: %w", m.Upstream, err)
	}
	m.upstream = u
	return nil
}

func (m MatchLatestReplay) MatchWithError(r *http.Request) (bool, error) {
	reqPath := r.URL.EscapedPath()
	reqNum, ok := parseReplayNum(path.Base(reqPath))
	if !ok {
		return false, nil
	}

	key := m.upstream.JoinPath(path.Dir(reqPath) + "/").String()
	indexCacheMu.Lock()
	entry, cached := indexCache[key]
	indexCacheMu.Unlock()

	// round numbers only go up, so this stays true however stale the entry is
	if cached && entry.found && reqNum < entry.highest {
		return false, nil
	}

	if !cached || time.Since(entry.fetchedAt) >= indexCacheTTL {
		highest, found, err := fetchHighest(r.Context(), key)
		if err != nil {
			// fail closed so the in-progress replay can't skip the auth
			return false, err
		}
		entry = cachedIndex{highest: highest, found: found, fetchedAt: time.Now()}
		indexCacheMu.Lock()
		indexCache[key] = entry
		indexCacheMu.Unlock()
	}

	return entry.found && reqNum == entry.highest, nil
}

func fetchHighest(ctx context.Context, indexURL string) (highest uint64, found bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, indexURL, nil)
	if err != nil {
		return 0, false, err
	}
	resp, err := indexClient.Do(req)
	if err != nil {
		return 0, false, fmt.Errorf("latest_replay: fetching index: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false, fmt.Errorf("latest_replay: fetching index %s: %s", indexURL, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, false, fmt.Errorf("latest_replay: reading index: %w", err)
	}

	// hopefully nginx doesnt change their template thingy or we're all fucked
	for _, chunk := range strings.Split(string(body), `href="`)[1:] {
		name, _, ok := strings.Cut(chunk, `"`)
		if !ok {
			continue
		}
		if n, ok := parseReplayNum(name); ok && (!found || n > highest) {
			highest, found = n, true
		}
	}
	return highest, found, nil
}

func parseReplayNum(name string) (uint64, bool) {
	s, ok := strings.CutPrefix(name, "round-")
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
	_ caddy.Provisioner                 = (*MatchLatestReplay)(nil)
	_ caddyhttp.RequestMatcherWithError = (*MatchLatestReplay)(nil)
	_ caddyfile.Unmarshaler             = (*MatchLatestReplay)(nil)
)
