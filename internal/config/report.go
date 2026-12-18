package config

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	tomlLine    = regexp.MustCompile(`toml: line (\d+)`)
	customEntry = regexp.MustCompile(`custom_commands #(\d+)`)
	keyConflict = regexp.MustCompile(`is bound to (\w+) and (\w+)`)
	unknownKey  = regexp.MustCompile(`unknown key (\S+)`)
)

// Report is the output of --validate for the warnings raised by the file
// content in data.
func Report(path string, data []byte, warnings []string) string {
	if len(warnings) == 0 {
		return "Config file OK: " + path
	}
	lines := strings.Split(string(data), "\n")
	var numbers, details []string
	for _, warning := range warnings {
		detail := "  " + warning
		if n := errorLine(lines, warning); n > 0 {
			number := strconv.Itoa(n)
			detail = "  line " + number + ": " + warning
			if !slices.Contains(numbers, number) {
				numbers = append(numbers, number)
			}
		}
		details = append(details, detail)
	}
	where := strings.Join(numbers, ", ")
	if where == "" {
		where = "unknown"
	}
	return "Failed to load config file. error line: " + where + "\n" + strings.Join(details, "\n")
}

// errorLine finds the 1-based line a warning is about, or 0. Only TOML errors
// carry a position, so the others are located by the names they mention.
func errorLine(lines []string, warning string) int {
	if m := tomlLine.FindStringSubmatch(warning); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	if m := customEntry.FindStringSubmatch(warning); m != nil {
		entry, _ := strconv.Atoi(m[1])
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "[[custom_commands]]") {
				if entry--; entry == 0 {
					return i + 1
				}
			}
		}
		return 0
	}
	words := strings.Fields(warning)
	if m := keyConflict.FindStringSubmatch(warning); m != nil {
		words = []string{m[2], m[1]} // the file may hold either side
	} else if m := unknownKey.FindStringSubmatch(warning); m != nil {
		words = []string{m[1]} // "key" itself is a custom command field
	}
	for _, word := range words {
		word = strings.Trim(word, `":;,`)
		word = word[strings.LastIndex(word, ".")+1:]
		assignment := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(word) + `\s*=`)
		if i := slices.IndexFunc(lines, assignment.MatchString); i >= 0 {
			return i + 1
		}
	}
	// A theme that cannot be loaded is named by theme.name.
	if strings.HasPrefix(warning, "theme: ") {
		return 1 + slices.IndexFunc(lines, regexp.MustCompile(`^\s*name\s*=`).MatchString)
	}
	return 0
}
