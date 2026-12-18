package manager

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// packagePages are the registry pages of the managers that have one, so their
// metadata does not need to be read.
var packagePages = map[string]string{
	"npm":      "https://www.npmjs.com/package/%s",
	"pnpm":     "https://www.npmjs.com/package/%s",
	"yarn":     "https://www.npmjs.com/package/%s",
	"bun":      "https://www.npmjs.com/package/%s",
	"pip":      "https://pypi.org/project/%s/",
	"uv":       "https://pypi.org/project/%s/",
	"poetry":   "https://pypi.org/project/%s/",
	"cargo":    "https://crates.io/crates/%s",
	"go":       "https://pkg.go.dev/%s",
	"composer": "https://packagist.org/packages/%s",
	"bundle":   "https://rubygems.org/gems/%s",
}

// homepageField matches "Homepage: x" (apt) and "URL   : x" (rpm, pacman).
var homepageField = regexp.MustCompile(`(?m)^(?:Homepage|URL)[ \t]*:[ \t]*(\S+)`)

// PageURL returns the web page of a package. It may run a read-only command, so
// it must not be called from the UI loop. The address is always http or https.
func (m Manager) PageURL(name string) (string, error) {
	if !ValidPackageName(name) {
		return "", fmt.Errorf("invalid package name %q", name)
	}
	if page, ok := packagePages[m.Name]; ok {
		// EscapedPath keeps the slashes and "@" of scoped and module names.
		return fmt.Sprintf(page, (&url.URL{Path: name}).EscapedPath()), nil
	}

	var argv []string
	switch m.Name {
	case "apt", "dnf", "zypper", "pacman", "makepkg":
		argv = m.Info
	case "brew":
		argv = []string{"brew", "info", "--json=v2"} // v2 also covers casks
	default:
		return "", fmt.Errorf("%s has no package pages", m.Name)
	}
	out, err := Run(m.Cmd(false, argv, name))
	if err != nil {
		return "", fmt.Errorf("could not read the metadata of %s: %w", name, err)
	}
	return homepage(m.Name, name, out)
}

// homepage extracts the address from the metadata of a package. The value was
// written by the packager, so anything but a web address is refused.
func homepage(managerName, name, out string) (string, error) {
	var address string
	if managerName == "brew" {
		var info struct {
			Formulae []struct{ Homepage string }
			Casks    []struct{ Homepage string }
		}
		if err := json.Unmarshal([]byte(out), &info); err != nil {
			return "", fmt.Errorf("could not read the metadata of %s: %w", name, err)
		}
		if entries := append(info.Formulae, info.Casks...); len(entries) > 0 {
			address = entries[0].Homepage
		}
	} else if match := homepageField.FindStringSubmatch(out); match != nil {
		address = match[1]
	}

	if address == "" || address == "None" {
		return "", fmt.Errorf("%s has no web page", name)
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || !(strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
		return "", fmt.Errorf("%s: not an http or https address: %q", name, address)
	}
	return address, nil
}
