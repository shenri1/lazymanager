// Package security checks installed packages against OSV.dev and reads
// lockfiles to include indirect dependencies in that check.
package security

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shenri1/lazymanager/internal/manager"
)

const (
	osvBatchURL  = "https://api.osv.dev/v1/querybatch"
	osvVulnURL   = "https://api.osv.dev/v1/vulns/"
	requestLimit = 8 << 20
	cacheTTL     = time.Hour
	batchSize    = 1000
)

var httpClient = &http.Client{Timeout: 12 * time.Second}

// Package is one installed package. Via is the dependency path when the
// package comes from a lockfile, e.g. "express → debug".
type Package struct {
	Name    string
	Version string
	Via     string
}

// Advisory is one OSV entry for a package.
type Advisory struct {
	ID        string   `json:"id"`
	Summary   string   `json:"summary"`
	Severity  string   `json:"severity"`
	Fixed     string   `json:"fixed,omitempty"`
	Affected  string   `json:"affected,omitempty"`
	Malicious bool     `json:"malicious,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
}

// URL returns the public OSV page for the advisory.
func (a Advisory) URL() string {
	return "https://osv.dev/vulnerability/" + url.PathEscape(a.ID)
}

// Rank orders advisories from most to least urgent: malicious, high/critical,
// medium/low/unknown. It matches the Updates panel order.
func (a Advisory) Rank() int {
	if a.Malicious {
		return 0
	}
	switch strings.ToLower(a.Severity) {
	case "critical", "high":
		return 1
	default:
		return 2
	}
}

// Finding is an affected package with all advisories found for it.
type Finding struct {
	Package    string
	Version    string
	Via        string
	Advisories []Advisory
}

// Report holds the findings of one manager.
type Report struct {
	Findings []Finding
}

// For merges every finding for name into one entry.
func (r Report) For(name string) (Finding, bool) {
	var out Finding
	seen := make(map[string]bool)
	for _, f := range r.Findings {
		if !strings.EqualFold(f.Package, name) {
			continue
		}
		if out.Package == "" {
			out.Package, out.Version, out.Via = f.Package, f.Version, f.Via
		}
		for _, a := range f.Advisories {
			if seen[a.ID] {
				continue
			}
			seen[a.ID] = true
			out.Advisories = append(out.Advisories, a)
		}
	}
	sort.SliceStable(out.Advisories, func(i, j int) bool {
		if out.Advisories[i].Rank() != out.Advisories[j].Rank() {
			return out.Advisories[i].Rank() < out.Advisories[j].Rank()
		}
		return out.Advisories[i].ID < out.Advisories[j].ID
	})
	return out, len(out.Advisories) > 0
}

// SafeVersion is the lowest version that fixes every advisory with a fix: the
// highest of their fixed versions. A malicious finding only trusts its own
// fix, so a version another advisory happens to fix is never proposed.
func (f Finding) SafeVersion() string {
	if len(f.Advisories) == 0 {
		return ""
	}
	if f.Advisories[0].Malicious {
		return f.Advisories[0].Fixed
	}
	var safe string
	for _, a := range f.Advisories {
		if a.Fixed != "" && (safe == "" || compareVersions(a.Fixed, safe) > 0) {
			safe = a.Fixed
		}
	}
	return safe
}

// Worst returns the most urgent advisory for name.
func (r Report) Worst(name string) (Advisory, bool) {
	f, ok := r.For(name)
	if !ok {
		return Advisory{}, false
	}
	return f.Advisories[0], true
}

// Counts returns the number of affected package names, split into malicious
// and otherwise vulnerable packages.
func (r Report) Counts() (malicious, vulnerable int) {
	worst := make(map[string]Advisory)
	for _, f := range r.Findings {
		for _, a := range f.Advisories {
			key := strings.ToLower(f.Package)
			if cur, ok := worst[key]; !ok || a.Rank() < cur.Rank() {
				worst[key] = a
			}
		}
	}
	for _, a := range worst {
		if a.Malicious {
			malicious++
		} else {
			vulnerable++
		}
	}
	return malicious, vulnerable
}

// EcosystemFor maps a lazymanager manager to its OSV ecosystem.
func EcosystemFor(managerName string) (string, bool) {
	switch managerName {
	case "npm", "pnpm", "yarn", "bun":
		return "npm", true
	case "pip", "uv", "poetry":
		return "PyPI", true
	case "cargo":
		return "crates.io", true
	case "go":
		return "Go", true
	case "composer":
		return "Packagist", true
	case "bundle":
		return "RubyGems", true
	}
	return "", false
}

type query struct {
	Package struct {
		Name      string `json:"name"`
		Ecosystem string `json:"ecosystem"`
	} `json:"package"`
	Version string `json:"version"`
}

type batchResponse struct {
	Results []struct {
		Vulns []struct {
			ID string `json:"id"`
		} `json:"vulns"`
	} `json:"results"`
}

type vulnEvent struct {
	Introduced string `json:"introduced"`
	Fixed      string `json:"fixed"`
}

type vulnAffected struct {
	Package struct {
		Name      string `json:"name"`
		Ecosystem string `json:"ecosystem"`
	} `json:"package"`
	Ranges []struct {
		Type   string      `json:"type"`
		Events []vulnEvent `json:"events"`
	} `json:"ranges"`
	Versions          []string       `json:"versions"`
	DatabaseSpecific  map[string]any `json:"database_specific"`
	EcosystemSpecific map[string]any `json:"ecosystem_specific"`
}

type vuln struct {
	ID       string `json:"id"`
	Summary  string `json:"summary"`
	Details  string `json:"details"`
	Aliases  []string
	Severity []struct {
		Type  string `json:"type"`
		Score string `json:"score"`
	} `json:"severity"`
	DatabaseSpecific  map[string]any `json:"database_specific"`
	EcosystemSpecific map[string]any `json:"ecosystem_specific"`
	Affected          []vulnAffected `json:"affected"`
}

type checkItem struct {
	Name       string
	Version    string
	Ecosystem  string
	Advisories []Advisory
}

type cacheEntry struct {
	CheckedAt  time.Time  `json:"checked_at"`
	Advisories []Advisory `json:"advisories"`
}

type cacheFile struct {
	Entries map[string]cacheEntry `json:"entries"`
}

var (
	cacheMu   sync.Mutex
	cachePath = defaultCachePath
)

func defaultCachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "lazymanager", "security.json")
}

func cacheKey(ecosystem, name, version string) string {
	return ecosystem + "\n" + name + "\n" + version
}

func loadCache() cacheFile {
	path := cachePath()
	if path == "" {
		return cacheFile{Entries: map[string]cacheEntry{}}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cacheFile{Entries: map[string]cacheEntry{}}
	}
	var c cacheFile
	if err := json.Unmarshal(data, &c); err != nil || c.Entries == nil {
		return cacheFile{Entries: map[string]cacheEntry{}}
	}
	return c
}

func saveCache(c cacheFile) {
	path := cachePath()
	if path == "" {
		return
	}
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// Check queries OSV.dev for the given packages. Results are cached on disk for
// one hour. When the network is unavailable, cached results are still used and
// the returned error explains the failure.
func Check(ctx context.Context, managerName string, packages []Package) (Report, error) {
	ecosystem, ok := EcosystemFor(managerName)
	if !ok {
		return Report{}, nil
	}

	items := make([]checkItem, 0, len(packages))
	byKey := make(map[string]int)
	keyFor := make([]string, len(packages))
	for i, p := range packages {
		name := strings.TrimSpace(manager.Sanitize(p.Name))
		version := normalizeVersion(ecosystem, p.Version)
		if !manager.ValidPackageName(name) || !manager.ValidPackageName(version) {
			continue
		}
		key := cacheKey(ecosystem, name, version)
		keyFor[i] = key
		if _, exists := byKey[key]; exists {
			continue
		}
		byKey[key] = len(items)
		items = append(items, checkItem{Name: name, Version: version, Ecosystem: ecosystem})
	}
	if len(items) == 0 {
		return Report{}, nil
	}

	now := time.Now()
	cacheMu.Lock()
	cached := loadCache()
	for i := range items {
		key := cacheKey(items[i].Ecosystem, items[i].Name, items[i].Version)
		entry, ok := cached.Entries[key]
		if ok && now.Sub(entry.CheckedAt) < cacheTTL {
			items[i].Advisories = entry.Advisories
		}
	}
	cacheMu.Unlock()

	var pending []int
	for i, it := range items {
		key := cacheKey(it.Ecosystem, it.Name, it.Version)
		if entry, ok := cached.Entries[key]; ok && now.Sub(entry.CheckedAt) < cacheTTL {
			continue
		}
		pending = append(pending, i)
	}

	var firstErr error
	if len(pending) > 0 {
		advisories, err := queryOSV(ctx, items, pending)
		if err != nil {
			firstErr = err
		}
		for i, advs := range advisories {
			items[i].Advisories = advs
		}

		cacheMu.Lock()
		fresh := loadCache()
		for i, it := range items {
			key := cacheKey(it.Ecosystem, it.Name, it.Version)
			if entry, ok := cached.Entries[key]; ok && now.Sub(entry.CheckedAt) < cacheTTL {
				fresh.Entries[key] = entry
				continue
			}
			advs, ok := advisories[i]
			if !ok || (len(advs) == 0 && firstErr != nil) {
				continue
			}
			fresh.Entries[key] = cacheEntry{CheckedAt: now, Advisories: advs}
		}
		saveCache(fresh)
		cacheMu.Unlock()
	}

	report := Report{}
	seen := make(map[string]bool)
	for i, p := range packages {
		key := keyFor[i]
		if key == "" {
			continue
		}
		idx, ok := byKey[key]
		if !ok || len(items[idx].Advisories) == 0 {
			continue
		}
		it := items[idx]
		dedupe := key + "\n" + p.Via
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		report.Findings = append(report.Findings, Finding{
			Package:    it.Name,
			Version:    it.Version,
			Via:        strings.TrimSpace(manager.Sanitize(p.Via)),
			Advisories: it.Advisories,
		})
	}
	sort.SliceStable(report.Findings, func(i, j int) bool {
		if report.Findings[i].Package != report.Findings[j].Package {
			return report.Findings[i].Package < report.Findings[j].Package
		}
		return report.Findings[i].Version < report.Findings[j].Version
	})
	return report, firstErr
}

// queryOSV runs the batch request and fetches the details of every advisory.
// The returned map is keyed by item index and only contains successful queries.
func queryOSV(ctx context.Context, items []checkItem, pending []int) (map[int][]Advisory, error) {
	result := make(map[int][]Advisory)
	idsByItem := make(map[int][]string)
	var firstErr error

	for start := 0; start < len(pending); start += batchSize {
		end := min(start+batchSize, len(pending))
		chunk := pending[start:end]
		queries := make([]query, len(chunk))
		for i, idx := range chunk {
			q := query{Version: items[idx].Version}
			q.Package.Name = items[idx].Name
			q.Package.Ecosystem = items[idx].Ecosystem
			queries[i] = q
		}
		var res batchResponse
		if err := postJSON(ctx, osvBatchURL, struct {
			Queries []query `json:"queries"`
		}{Queries: queries}, &res); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if len(res.Results) != len(chunk) {
			if firstErr == nil {
				firstErr = fmt.Errorf("osv: got %d results for %d queries", len(res.Results), len(chunk))
			}
			continue
		}
		for i, r := range res.Results {
			idx := chunk[i]
			result[idx] = []Advisory{}
			for _, v := range r.Vulns {
				id := strings.TrimSpace(v.ID)
				if validID(id) {
					idsByItem[idx] = append(idsByItem[idx], id)
				}
			}
		}
	}

	ids := make([]string, 0)
	seenID := make(map[string]bool)
	for _, list := range idsByItem {
		for _, id := range list {
			if !seenID[id] {
				seenID[id] = true
				ids = append(ids, id)
			}
		}
	}
	sort.Strings(ids)
	details, detailErr := fetchDetails(ctx, ids)
	if detailErr != nil && firstErr == nil {
		firstErr = detailErr
	}

	for idx, list := range idsByItem {
		advs := make([]Advisory, 0, len(list))
		for _, id := range list {
			v, ok := details[id]
			if !ok {
				continue
			}
			advs = append(advs, buildAdvisory(v, items[idx].Ecosystem, items[idx].Name, items[idx].Version))
		}
		sort.SliceStable(advs, func(i, j int) bool {
			if advs[i].Rank() != advs[j].Rank() {
				return advs[i].Rank() < advs[j].Rank()
			}
			return advs[i].ID < advs[j].ID
		})
		result[idx] = advs
	}
	return result, firstErr
}

func fetchDetails(ctx context.Context, ids []string) (map[string]*vuln, error) {
	details := make(map[string]*vuln)
	if len(ids) == 0 {
		return details, nil
	}
	sem := make(chan struct{}, 8)
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
	)
	for _, id := range ids {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				mu.Lock()
				if firstErr == nil {
					firstErr = ctx.Err()
				}
				mu.Unlock()
				return
			}
			defer func() { <-sem }()

			v, err := fetchVuln(ctx, id)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("vuln %s: %w", id, err)
				}
				return
			}
			details[id] = v
		}()
	}
	wg.Wait()
	return details, firstErr
}

func fetchVuln(ctx context.Context, id string) (*vuln, error) {
	var v vuln
	if err := getJSON(ctx, osvVulnURL+url.PathEscape(id), &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func buildAdvisory(v *vuln, ecosystem, name, installed string) Advisory {
	id := strings.TrimSpace(manager.Sanitize(v.ID))
	a := Advisory{
		ID:       id,
		Summary:  summary(v),
		Severity: severity(v),
		Aliases:  cleanAliases(v.Aliases),
	}
	a.Malicious = strings.HasPrefix(id, "MAL-")
	for _, alias := range a.Aliases {
		if strings.HasPrefix(alias, "MAL-") {
			a.Malicious = true
		}
	}
	if a.Malicious {
		a.Severity = "malicious"
	}
	a.Fixed = findFixed(v, ecosystem, name, installed)
	a.Affected = describeAffected(v, ecosystem, name)
	return a
}

func summary(v *vuln) string {
	s := strings.TrimSpace(manager.Sanitize(v.Summary))
	if s == "" {
		s = strings.TrimSpace(manager.Sanitize(v.Details))
	}
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > 300 {
		s = string([]rune(s)[:297]) + "…"
	}
	if s == "" {
		s = "security advisory"
	}
	return s
}

func cleanAliases(in []string) []string {
	out := make([]string, 0, len(in))
	for _, a := range in {
		a = strings.TrimSpace(manager.Sanitize(a))
		if a != "" && validID(a) {
			out = append(out, a)
		}
	}
	return out
}

func validID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.", r) {
			continue
		}
		return false
	}
	return true
}

func severity(v *vuln) string {
	for _, m := range []map[string]any{v.DatabaseSpecific, v.EcosystemSpecific} {
		if s := severityFromMap(m); s != "" {
			return s
		}
	}
	for _, a := range v.Affected {
		for _, m := range []map[string]any{a.DatabaseSpecific, a.EcosystemSpecific} {
			if s := severityFromMap(m); s != "" {
				return s
			}
		}
	}
	for _, s := range v.Severity {
		if level := scoreSeverity(s.Score); level != "" {
			return level
		}
	}
	return "unknown"
}

func severityFromMap(m map[string]any) string {
	if m == nil {
		return ""
	}
	for _, key := range []string{"severity", "severity_level"} {
		if s, ok := m[key].(string); ok {
			return normalizeSeverity(s)
		}
	}
	return ""
}

func normalizeSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical":
		return "critical"
	case "high":
		return "high"
	case "moderate", "medium":
		return "medium"
	case "low":
		return "low"
	case "unknown", "":
		return ""
	default:
		return "unknown"
	}
}

func scoreSeverity(score string) string {
	score = strings.TrimSpace(score)
	if score == "" {
		return ""
	}
	value, err := strconv.ParseFloat(score, 64)
	if err != nil {
		return ""
	}
	switch {
	case value >= 9:
		return "critical"
	case value >= 7:
		return "high"
	case value >= 4:
		return "medium"
	case value > 0:
		return "low"
	}
	return "unknown"
}

func matchesAffected(a vulnAffected, ecosystem, name string) bool {
	return strings.EqualFold(a.Package.Ecosystem, ecosystem) && strings.EqualFold(a.Package.Name, name)
}

func findFixed(v *vuln, ecosystem, name, installed string) string {
	var fixed []string
	for _, a := range v.Affected {
		if !matchesAffected(a, ecosystem, name) {
			continue
		}
		for _, r := range a.Ranges {
			for _, e := range r.Events {
				f := strings.TrimSpace(e.Fixed)
				if f != "" && f != "0" && f != "*" {
					fixed = append(fixed, f)
				}
			}
		}
	}
	if len(fixed) == 0 {
		return ""
	}
	sort.SliceStable(fixed, func(i, j int) bool { return compareVersions(fixed[i], fixed[j]) < 0 })
	for _, f := range fixed {
		if compareVersions(f, installed) > 0 {
			return f
		}
	}
	return fixed[0]
}

func describeAffected(v *vuln, ecosystem, name string) string {
	var parts []string
	for _, a := range v.Affected {
		if !matchesAffected(a, ecosystem, name) {
			continue
		}
		if len(a.Versions) > 0 {
			versions := a.Versions
			if len(versions) > 8 {
				versions = append(append([]string{}, versions[:8]...), "…")
			}
			parts = append(parts, strings.Join(versions, ", "))
		}
		for _, r := range a.Ranges {
			introduced := ""
			for _, e := range r.Events {
				if e.Introduced != "" {
					introduced = e.Introduced
				}
				if e.Fixed != "" {
					if introduced == "" || introduced == "0" {
						parts = append(parts, "< "+e.Fixed)
					} else {
						parts = append(parts, ">= "+introduced+", < "+e.Fixed)
					}
					introduced = ""
				}
			}
			if introduced != "" && introduced != "0" {
				parts = append(parts, ">= "+introduced)
			}
		}
	}
	s := strings.Join(parts, "; ")
	if len([]rune(s)) > 300 {
		s = string([]rune(s)[:297]) + "…"
	}
	return strings.TrimSpace(manager.Sanitize(s))
}

// compareVersions is a small, ecosystem-agnostic comparison. It handles the
// numeric dotted versions used for the fixed-version hint; prerelease labels
// compare lexically, which is sufficient for choosing a safe next version.
func compareVersions(a, b string) int {
	a = strings.TrimPrefix(strings.TrimSpace(a), "v")
	b = strings.TrimPrefix(strings.TrimSpace(b), "v")
	as := versionParts(a)
	bs := versionParts(b)
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y string
		if i < len(as) {
			x = as[i]
		}
		if i < len(bs) {
			y = bs[i]
		}
		if x == y {
			continue
		}
		xn, xerr := strconv.Atoi(x)
		yn, yerr := strconv.Atoi(y)
		if xerr == nil && yerr == nil {
			if xn < yn {
				return -1
			}
			return 1
		}
		if xerr == nil {
			return 1 // a numeric segment sorts after an empty/prerelease one
		}
		if yerr == nil {
			return -1
		}
		if x < y {
			return -1
		}
		return 1
	}
	return 0
}

func versionParts(v string) []string {
	v = strings.SplitN(v, "+", 2)[0]
	return strings.FieldsFunc(v, func(r rune) bool {
		return r == '.' || r == '-' || r == '_'
	})
}

func normalizeVersion(ecosystem, version string) string {
	version = strings.TrimSpace(version)
	version = strings.TrimPrefix(version, "=")
	if ecosystem != "Go" {
		if len(version) > 1 && (version[0] == 'v' || version[0] == 'V') && version[1] >= '0' && version[1] <= '9' {
			version = version[1:]
		}
	}
	return version
}

func getJSON(ctx context.Context, rawURL string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "lazymanager")
	req.Header.Set("Accept", "application/json")
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", req.URL.Host, res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, requestLimit)).Decode(v); err != nil {
		return fmt.Errorf("%s: %w", req.URL.Host, err)
	}
	return nil
}

func postJSON(ctx context.Context, rawURL string, in, out any) error {
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "lazymanager")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", req.URL.Host, res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, requestLimit)).Decode(out); err != nil {
		return fmt.Errorf("%s: %w", req.URL.Host, err)
	}
	return nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
