package manager

import "testing"

func TestPageURL(t *testing.T) {
	tests := []struct{ manager, name, want string }{
		{"npm", "@types/node", "https://www.npmjs.com/package/@types/node"},
		{"pnpm", "react", "https://www.npmjs.com/package/react"},
		{"yarn", "react", "https://www.npmjs.com/package/react"},
		{"bun", "react", "https://www.npmjs.com/package/react"},
		{"pip", "flask", "https://pypi.org/project/flask/"},
		{"uv", "flask", "https://pypi.org/project/flask/"},
		{"poetry", "flask", "https://pypi.org/project/flask/"},
		{"cargo", "serde", "https://crates.io/crates/serde"},
		{"go", "golang.org/x/net", "https://pkg.go.dev/golang.org/x/net"},
		{"composer", "monolog/monolog", "https://packagist.org/packages/monolog/monolog"},
		{"bundle", "rails", "https://rubygems.org/gems/rails"},
		{"npm", "a?b#c", "https://www.npmjs.com/package/a%3Fb%23c"},
	}
	for _, tt := range tests {
		got, err := Manager{Name: tt.manager}.PageURL(tt.name)
		if err != nil || got != tt.want {
			t.Errorf("%s %s = %q, %v; want %q", tt.manager, tt.name, got, err, tt.want)
		}
	}
	for _, m := range []Manager{{Name: "apk"}, {Name: "npm"}} {
		if _, err := m.PageURL("--help"); err == nil {
			t.Errorf("%s: an option-like name must be refused", m.Name)
		}
	}
	if _, err := (Manager{Name: "apk"}).PageURL("curl"); err == nil {
		t.Error("apk has no package pages")
	}
}

func TestHomepage(t *testing.T) {
	tests := []struct{ manager, out, want string }{
		{"apt", "Package: curl\nHomepage: https://curl.se/\n", "https://curl.se/"},
		{"dnf", "Name        : curl\nURL         : https://curl.se/\n", "https://curl.se/"},
		{"zypper", "URL         : http://curl.se\n", "http://curl.se"},
		{"pacman", "Name            : curl\nURL             : https://curl.se/\n", "https://curl.se/"},
		{"brew", `{"formulae":[{"homepage":"https://curl.se"}],"casks":[]}`, "https://curl.se"},
		{"brew", `{"formulae":[],"casks":[{"homepage":"https://example.org"}]}`, "https://example.org"},
		{"apt", "Package: curl\n", ""},
		{"pacman", "URL             : None\n", ""},
		{"apt", "Homepage: file:///etc/passwd\n", ""},
		{"apt", "Homepage: javascript:alert(1)\n", ""},
		{"brew", "not json", ""},
	}
	for _, tt := range tests {
		got, err := homepage(tt.manager, "curl", tt.out)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%s %q = %q, %v; want %q", tt.manager, tt.out, got, err, tt.want)
		}
	}
}
