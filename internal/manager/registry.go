package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

// Registry keys shown by the search UI.
const (
	RegistryNPM       = "npm"
	RegistryCrates    = "crates.io"
	RegistryPackagist = "packagist"
	RegistryRubyGems  = "rubygems"
	RegistryPyPI      = "PyPI"
	RegistryGo        = "go"
)

const registryTimeout = 10 * time.Second

var registryHTTP = &http.Client{Timeout: registryTimeout}

const (
	npmRegistryURL       = "https://registry.npmjs.org/-/v1/search"
	cratesRegistryURL    = "https://crates.io/api/v1/crates"
	packagistRegistryURL = "https://packagist.org/search.json"
	rubygemsRegistryURL  = "https://rubygems.org/api/v1/search.json"
	pypiRegistryURL      = "https://pypi.org/pypi"
)

var errRegistryNotFound = errors.New("not found")

// SearchResult is one package returned by a registry.
type SearchResult struct {
	Name        string
	Version     string
	Description string
	Downloads   int64
}

// Registry searches one language package registry.
type Registry interface {
	Search(ctx context.Context, query string) ([]SearchResult, error)
}

// RegistryNames lists the registries offered by the global search, in display
// order.
func RegistryNames() []string {
	return []string{RegistryNPM, RegistryCrates, RegistryPackagist, RegistryRubyGems, RegistryPyPI, RegistryGo}
}

// RegistryByName returns the registry with the given display name.
func RegistryByName(name string) (Registry, bool) {
	switch name {
	case RegistryNPM:
		return npmRegistry{}, true
	case RegistryCrates:
		return cratesRegistry{}, true
	case RegistryPackagist:
		return packagistRegistry{}, true
	case RegistryRubyGems:
		return rubygemsRegistry{}, true
	case RegistryPyPI:
		return pypiRegistry{}, true
	case RegistryGo:
		return goRegistry{}, true
	}
	return nil, false
}

// RegistryNameFor returns the registry used by a package manager. It is false
// for managers without a supported registry, such as go.
func RegistryNameFor(managerName string) (string, bool) {
	switch managerName {
	case "npm", "pnpm", "yarn", "bun":
		return RegistryNPM, true
	case "cargo":
		return RegistryCrates, true
	case "composer":
		return RegistryPackagist, true
	case "bundle":
		return RegistryRubyGems, true
	case "pip", "uv", "poetry":
		return RegistryPyPI, true
	}
	return "", false
}

// ValidPackageName rejects empty names, option-like names and whitespace or
// control characters before a result is passed to an install command.
func ValidPackageName(name string) bool {
	if name == "" || len(name) > 256 || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return Sanitize(name) == name
}

func haveBin(name string) bool {
	_, err := lookPath(name)
	return err == nil
}

// GlobalInstallCommands returns the commands that install names globally for a
// registry. The commands never use sudo; ok is false when no supported binary
// is available.
func GlobalInstallCommands(registry string, names ...string) ([]*exec.Cmd, bool) {
	if len(names) == 0 {
		return nil, false
	}
	for _, name := range names {
		if !ValidPackageName(name) {
			return nil, false
		}
	}
	command := func(argv ...string) *exec.Cmd {
		return exec.Command(argv[0], argv[1:]...)
	}
	switch registry {
	case RegistryNPM:
		if !haveBin("npm") {
			return nil, false
		}
		return []*exec.Cmd{command(append([]string{"npm", "install", "-g"}, names...)...)}, true
	case RegistryCrates:
		if !haveBin("cargo") {
			return nil, false
		}
		return []*exec.Cmd{command(append([]string{"cargo", "install"}, names...)...)}, true
	case RegistryRubyGems:
		if !haveBin("gem") {
			return nil, false
		}
		return []*exec.Cmd{command(append([]string{"gem", "install"}, names...)...)}, true
	case RegistryPackagist:
		if !haveBin("composer") {
			return nil, false
		}
		return []*exec.Cmd{command(append([]string{"composer", "global", "require"}, names...)...)}, true
	case RegistryGo:
		if !haveBin("go") {
			return nil, false
		}
		cmds := make([]*exec.Cmd, 0, len(names))
		for _, name := range names {
			if !strings.Contains(name, "@") {
				name += "@latest"
			}
			cmds = append(cmds, command("go", "install", name))
		}
		return cmds, true
	case RegistryPyPI:
		tool := []string{"uv", "tool", "install"}
		switch {
		case haveBin("uv"):
		case haveBin("pipx"):
			tool = []string{"pipx", "install"}
		default:
			return nil, false
		}
		// Neither tool installs several packages in one invocation.
		cmds := make([]*exec.Cmd, 0, len(names))
		for _, name := range names {
			cmds = append(cmds, command(append(append([]string{}, tool...), name)...))
		}
		return cmds, true
	}
	return nil, false
}

// GlobalInstallHint names the binaries that can install a registry's packages
// globally.
func GlobalInstallHint(registry string) string {
	switch registry {
	case RegistryNPM:
		return "npm"
	case RegistryCrates:
		return "cargo"
	case RegistryRubyGems:
		return "gem"
	case RegistryPackagist:
		return "composer"
	case RegistryGo:
		return "go"
	case RegistryPyPI:
		return "uv or pipx"
	}
	return registry
}

func fetchJSON(ctx context.Context, rawURL string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "lazymanager")
	req.Header.Set("Accept", "application/json")
	res, err := registryHTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return errRegistryNotFound
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", req.URL.Host, res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(v); err != nil {
		return fmt.Errorf("%s: %w", req.URL.Host, err)
	}
	return nil
}

func sanitizeResult(r SearchResult) SearchResult {
	r.Name = strings.TrimSpace(Sanitize(r.Name))
	r.Version = strings.TrimSpace(Sanitize(r.Version))
	r.Description = strings.TrimSpace(Sanitize(r.Description))
	return r
}

func cleanResults(results []SearchResult) []SearchResult {
	out := make([]SearchResult, 0, len(results))
	for _, r := range results {
		r = sanitizeResult(r)
		if ValidPackageName(r.Name) {
			out = append(out, r)
		}
	}
	return out
}

type npmRegistry struct{}

type npmResponse struct {
	Objects []struct {
		Package struct {
			Name        string `json:"name"`
			Version     string `json:"version"`
			Description string `json:"description"`
		} `json:"package"`
		Downloads struct {
			Monthly int64 `json:"monthly"`
		} `json:"downloads"`
	} `json:"objects"`
}

func (npmRegistry) Search(ctx context.Context, query string) ([]SearchResult, error) {
	u := npmRegistryURL + "?size=50&text=" + url.QueryEscape(query)
	var res npmResponse
	if err := fetchJSON(ctx, u, &res); err != nil {
		return nil, err
	}
	results := make([]SearchResult, 0, len(res.Objects))
	for _, o := range res.Objects {
		results = append(results, SearchResult{
			Name:        o.Package.Name,
			Version:     o.Package.Version,
			Description: o.Package.Description,
			Downloads:   o.Downloads.Monthly,
		})
	}
	return cleanResults(results), nil
}

type cratesRegistry struct{}

type cratesResponse struct {
	Crates []struct {
		Name        string `json:"name"`
		MaxVersion  string `json:"max_version"`
		Description string `json:"description"`
		Downloads   int64  `json:"downloads"`
	} `json:"crates"`
}

func (cratesRegistry) Search(ctx context.Context, query string) ([]SearchResult, error) {
	u := cratesRegistryURL + "?per_page=50&q=" + url.QueryEscape(query)
	var res cratesResponse
	if err := fetchJSON(ctx, u, &res); err != nil {
		return nil, err
	}
	results := make([]SearchResult, 0, len(res.Crates))
	for _, c := range res.Crates {
		results = append(results, SearchResult{
			Name:        c.Name,
			Version:     c.MaxVersion,
			Description: c.Description,
			Downloads:   c.Downloads,
		})
	}
	return cleanResults(results), nil
}

type packagistRegistry struct{}

type packagistResponse struct {
	Results []struct {
		Name        string `json:"name"`
		Version     string `json:"version"`
		Description string `json:"description"`
		Downloads   int64  `json:"downloads"`
	} `json:"results"`
}

func (packagistRegistry) Search(ctx context.Context, query string) ([]SearchResult, error) {
	u := packagistRegistryURL + "?q=" + url.QueryEscape(query)
	var res packagistResponse
	if err := fetchJSON(ctx, u, &res); err != nil {
		return nil, err
	}
	results := make([]SearchResult, 0, len(res.Results))
	for _, r := range res.Results {
		results = append(results, SearchResult{
			Name:        r.Name,
			Version:     r.Version,
			Description: r.Description,
			Downloads:   r.Downloads,
		})
	}
	return cleanResults(results), nil
}

type rubygemsRegistry struct{}

type rubygemsResult struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Info      string `json:"info"`
	Downloads int64  `json:"downloads"`
}

func (rubygemsRegistry) Search(ctx context.Context, query string) ([]SearchResult, error) {
	u := rubygemsRegistryURL + "?query=" + url.QueryEscape(query)
	var res []rubygemsResult
	if err := fetchJSON(ctx, u, &res); err != nil {
		return nil, err
	}
	results := make([]SearchResult, 0, len(res))
	for _, r := range res {
		results = append(results, SearchResult{
			Name:        r.Name,
			Version:     r.Version,
			Description: r.Info,
			Downloads:   r.Downloads,
		})
	}
	return cleanResults(results), nil
}

type pypiRegistry struct{}

type pypiResponse struct {
	Info struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Summary string `json:"summary"`
	} `json:"info"`
}

func (pypiRegistry) Search(ctx context.Context, query string) ([]SearchResult, error) {
	name := strings.TrimSpace(query)
	if !ValidPackageName(name) {
		return nil, nil
	}
	u := pypiRegistryURL + "/" + url.PathEscape(name) + "/json"
	var res pypiResponse
	if err := fetchJSON(ctx, u, &res); err != nil {
		if errors.Is(err, errRegistryNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if res.Info.Name == "" {
		return nil, nil
	}
	return cleanResults([]SearchResult{{
		Name:        res.Info.Name,
		Version:     res.Info.Version,
		Description: res.Info.Summary,
	}}), nil
}

// goRegistry has no search: pkg.go.dev exposes no stable public search API.
// The global search still accepts a typed module path for "go install".
type goRegistry struct{}

func (goRegistry) Search(context.Context, string) ([]SearchResult, error) {
	return nil, nil
}
