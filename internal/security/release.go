package security

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

// RecentVersions returns the updates published less than days ago, keyed by
// package name. Only ecosystems with a public release-date API are covered.
func RecentVersions(ctx context.Context, managerName string, updates []Package, days int) (map[string]string, error) {
	ecosystem, ok := EcosystemFor(managerName)
	if !ok || days <= 0 {
		return nil, nil
	}
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	out := make(map[string]string)
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
	)
	sem := make(chan struct{}, 6)
	for _, p := range updates {
		name := strings.TrimSpace(p.Name)
		version := strings.TrimSpace(p.Version)
		if name == "" || !looksVersion(version) {
			continue
		}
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

			published, err := releaseTime(ctx, ecosystem, name, version)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			if !published.IsZero() && published.After(cutoff) {
				out[name] = version
			}
		}()
	}
	wg.Wait()
	return out, firstErr
}

type releaseEntry struct {
	Published time.Time
	Fetched   time.Time
}

var (
	releaseMu    sync.Mutex
	releaseCache = make(map[string]releaseEntry)
)

func releaseTime(ctx context.Context, ecosystem, name, version string) (time.Time, error) {
	key := ecosystem + "\n" + name + "\n" + version
	releaseMu.Lock()
	entry, ok := releaseCache[key]
	releaseMu.Unlock()
	if ok && time.Since(entry.Fetched) < cacheTTL {
		return entry.Published, nil
	}

	var (
		published time.Time
		err       error
	)
	switch ecosystem {
	case "npm":
		published, err = npmReleaseTime(ctx, name, version)
	case "PyPI":
		published, err = pypiReleaseTime(ctx, name, version)
	case "crates.io":
		published, err = cratesReleaseTime(ctx, name, version)
	case "Go":
		published, err = goReleaseTime(ctx, name, version)
	case "Packagist":
		published, err = packagistReleaseTime(ctx, name, version)
	case "RubyGems":
		published, err = rubygemsReleaseTime(ctx, name, version)
	}
	if err == nil {
		releaseMu.Lock()
		releaseCache[key] = releaseEntry{Published: published, Fetched: time.Now()}
		releaseMu.Unlock()
	}
	return published, err
}

func npmReleaseTime(ctx context.Context, name, version string) (time.Time, error) {
	var res struct {
		Time map[string]string `json:"time"`
	}
	if err := getJSON(ctx, "https://registry.npmjs.org/"+url.PathEscape(name), &res); err != nil {
		return time.Time{}, err
	}
	return parseReleaseDate(res.Time[version])
}

func pypiReleaseTime(ctx context.Context, name, version string) (time.Time, error) {
	var res struct {
		URLs []struct {
			UploadTimeISO string `json:"upload_time_iso_8601"`
			UploadTime    string `json:"upload_time"`
		} `json:"urls"`
	}
	u := "https://pypi.org/pypi/" + url.PathEscape(name) + "/" + url.PathEscape(version) + "/json"
	if err := getJSON(ctx, u, &res); err != nil {
		return time.Time{}, err
	}
	for _, item := range res.URLs {
		if item.UploadTimeISO != "" {
			return parseReleaseDate(item.UploadTimeISO)
		}
		if item.UploadTime != "" {
			return parseReleaseDate(item.UploadTime)
		}
	}
	return time.Time{}, nil
}

func cratesReleaseTime(ctx context.Context, name, version string) (time.Time, error) {
	var res struct {
		Version struct {
			CreatedAt string `json:"created_at"`
		} `json:"version"`
	}
	u := "https://crates.io/api/v1/crates/" + url.PathEscape(name) + "/" + url.PathEscape(version)
	if err := getJSON(ctx, u, &res); err != nil {
		return time.Time{}, err
	}
	return parseReleaseDate(res.Version.CreatedAt)
}

func goReleaseTime(ctx context.Context, name, version string) (time.Time, error) {
	var res struct {
		Time string `json:"Time"`
	}
	u := "https://proxy.golang.org/" + escapeGoModule(name) + "/@v/" + url.PathEscape(version) + ".info"
	if err := getJSON(ctx, u, &res); err != nil {
		return time.Time{}, err
	}
	return parseReleaseDate(res.Time)
}

func packagistReleaseTime(ctx context.Context, name, version string) (time.Time, error) {
	var res struct {
		Packages map[string][]struct {
			Version string `json:"version"`
			Time    string `json:"time"`
		} `json:"packages"`
	}
	if err := getJSON(ctx, "https://repo.packagist.org/p2/"+escapePath(name)+".json", &res); err != nil {
		return time.Time{}, err
	}
	for _, p := range res.Packages {
		for _, v := range p {
			if sameVersion(v.Version, version) {
				return parseReleaseDate(v.Time)
			}
		}
	}
	return time.Time{}, nil
}

func rubygemsReleaseTime(ctx context.Context, name, version string) (time.Time, error) {
	var res []struct {
		Number    string `json:"number"`
		CreatedAt string `json:"created_at"`
	}
	if err := getJSON(ctx, "https://rubygems.org/api/v1/versions/"+url.PathEscape(name)+".json", &res); err != nil {
		return time.Time{}, err
	}
	for _, v := range res {
		if sameVersion(v.Number, version) {
			return parseReleaseDate(v.CreatedAt)
		}
	}
	return time.Time{}, nil
}

func parseReleaseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("release date %q: %w", s, err)
	}
	return t, nil
}

func sameVersion(a, b string) bool {
	a = strings.TrimPrefix(strings.TrimSpace(a), "v")
	b = strings.TrimPrefix(strings.TrimSpace(b), "v")
	return a == b
}

// escapePath escapes a package name while keeping its slashes as separators.
func escapePath(name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// escapeGoModule implements the uppercase escaping required by proxy.golang.org.
func escapeGoModule(path string) string {
	var b strings.Builder
	for _, r := range path {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return escapePath(b.String())
}
