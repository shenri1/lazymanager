package manager

import (
	"slices"
	"testing"
)

func TestParseListASCIITree(t *testing.T) {
	out := "app@1.0.0 /tmp/app\n+-- is-odd@2.0.0\n| `-- is-number@4.0.0\n`-- @types/node@1.0.0\n"
	want := []Package{{Name: "is-odd", Version: "2.0.0"}, {Name: "is-number", Version: "4.0.0"}, {Name: "@types/node", Version: "1.0.0"}}
	if got := ParseList(out); !slices.Equal(got, want) {
		t.Errorf("got %#v", got)
	}
}

func TestParseListEmptyGemfile(t *testing.T) {
	if got := ParseList("No gems in the Gemfile\n"); len(got) != 0 {
		t.Errorf("got %#v", got)
	}
}
