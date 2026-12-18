package ui

import (
	"strings"

	"github.com/shenri1/lazymanager/internal/config"
)

type action int

const (
	actNone action = iota
	actQuit
	actHelp
	actCommandLog
	actRefresh
	actUp
	actDown
	actPageUp
	actPageDown
	actTop
	actBottom
	actNextPanel
	actPrevPanel
	actNextTab
	actPrevTab
	actFocusManagers
	actFocusPackages
	actFocusUpdates
	actFocusDetails
	actFilter
	actSearch
	actSearchGlobal
	actInstall
	actRemove
	actUpgrade
	actUpgradeAll
	actUpgradeEverything
	actUndo
	actCleanup
	actInfo
	actMark
	actMarkRange
	actMarkAll
	actOpen
)

var actionByName = map[string]action{
	"quit":               actQuit,
	"help":               actHelp,
	"command_log":        actCommandLog,
	"refresh":            actRefresh,
	"up":                 actUp,
	"down":               actDown,
	"page_up":            actPageUp,
	"page_down":          actPageDown,
	"top":                actTop,
	"bottom":             actBottom,
	"next_panel":         actNextPanel,
	"prev_panel":         actPrevPanel,
	"next_tab":           actNextTab,
	"prev_tab":           actPrevTab,
	"focus_managers":     actFocusManagers,
	"focus_packages":     actFocusPackages,
	"focus_updates":      actFocusUpdates,
	"focus_details":      actFocusDetails,
	"filter":             actFilter,
	"search":             actSearch,
	"search_global":      actSearchGlobal,
	"install":            actInstall,
	"remove":             actRemove,
	"upgrade":            actUpgrade,
	"upgrade_all":        actUpgradeAll,
	"upgrade_everything": actUpgradeEverything,
	"undo":               actUndo,
	"cleanup":            actCleanup,
	"info":               actInfo,
	"mark":               actMark,
	"mark_range":         actMarkRange,
	"mark_all":           actMarkAll,
	"open":               actOpen,
}

type keymap struct {
	byKey    map[string]action
	byAction map[action][]string
	custom   []config.CustomCommand // listed in the help
}

func newKeymap(bindings map[string]config.KeyList) keymap {
	km := keymap{
		byKey:    make(map[string]action, len(bindings)),
		byAction: make(map[action][]string, len(bindings)),
	}
	for _, name := range config.Actions() {
		a, ok := actionByName[name]
		if !ok {
			continue
		}
		keys := bindings[name]
		km.byAction[a] = append([]string(nil), keys...)
		for _, key := range keys {
			if _, taken := km.byKey[key]; !taken {
				km.byKey[key] = a
			}
		}
	}
	return km
}

func (k keymap) action(key string) action {
	if key == " " {
		key = "space" // config values are trimmed, so the key needs a name
	}
	return k.byKey[key]
}

func (k keymap) label(a action) string {
	keys := k.byAction[a]
	if len(keys) == 0 {
		return ""
	}
	return displayKey(keys[0])
}

func (k keymap) keysLabel(a action) string {
	keys := k.byAction[a]
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, displayKey(key))
	}
	return strings.Join(out, " / ")
}

func (k keymap) hint(actions ...action) string {
	var parts []string
	for _, a := range actions {
		if label := k.label(a); label != "" {
			parts = append(parts, label)
		}
	}
	return strings.Join(parts, "/")
}

func displayKey(key string) string {
	switch key {
	case "right":
		return "→"
	case "left":
		return "←"
	case "up":
		return "↑"
	case "down":
		return "↓"
	}
	return key
}

// helpText is generated from the active keymap so remapped keys are always
// documented correctly.
func helpText(k keymap) string {
	lines := []struct {
		keys string
		desc string
	}{
		{k.keysLabel(actNextPanel), "next panel"},
		{k.keysLabel(actPrevPanel), "previous panel"},
		{k.keysLabel(actNextTab), "next managers tab"},
		{k.keysLabel(actPrevTab), "previous managers tab"},
		{k.keysLabel(actFocusManagers), "focus managers"},
		{k.keysLabel(actFocusPackages), "focus packages"},
		{k.keysLabel(actFocusUpdates), "focus updates"},
		{k.keysLabel(actFocusDetails), "focus details"},
		{k.keysLabel(actUp), "move up"},
		{k.keysLabel(actDown), "move down"},
		{k.keysLabel(actPageUp), "move a page up"},
		{k.keysLabel(actPageDown), "move a page down"},
		{k.keysLabel(actTop), "jump to top"},
		{k.keysLabel(actBottom), "jump to bottom"},
		{k.keysLabel(actFilter), "filter packages or updates"},
		{k.keysLabel(actSearch), "search remote"},
		{k.keysLabel(actSearchGlobal), "search any registry"},
		{k.keysLabel(actInstall), "install"},
		{k.keysLabel(actMark), "mark or unmark a package"},
		{k.keysLabel(actMarkRange), "start or end a range of marks"},
		{k.keysLabel(actMarkAll), "mark or unmark all visible"},
		{k.keysLabel(actRemove), "remove selected or marked packages"},
		{k.keysLabel(actUpgrade), "upgrade selected or marked packages"},
		{k.keysLabel(actUpgradeAll), "upgrade all"},
		{k.keysLabel(actUpgradeEverything), "upgrade everything"},
		{k.keysLabel(actUndo), "undo last project operation"},
		{k.keysLabel(actCleanup), "clean orphans and cache (preview first)"},
		{k.keysLabel(actRefresh), "refresh packages and updates"},
		{k.keysLabel(actInfo), "load info"},
		{k.keysLabel(actOpen), "open the package page"},
		{k.keysLabel(actCommandLog), "command log"},
		{k.keysLabel(actHelp), "close help"},
		{k.keysLabel(actQuit), "quit"},
	}

	var b strings.Builder
	b.WriteString("lazymanager — keys\n\n")
	for _, line := range lines {
		if line.keys == "" {
			continue
		}
		b.WriteString("  ")
		b.WriteString(padRight(line.keys, 18))
		b.WriteString(line.desc)
		b.WriteString("\n")
	}
	b.WriteString("\n  mouse              click to focus/select/tab, wheel to move/scroll\n")
	b.WriteString("  esc                cancel prompt / clear range, filter, then marks")
	if len(k.custom) > 0 {
		b.WriteString("\n\ncustom commands")
	}
	for _, cc := range k.custom {
		desc := cc.Description
		if desc == "" {
			desc = strings.Join(cc.Command, " ")
		}
		where := cc.Context
		if len(cc.Managers) > 0 {
			where += ": " + strings.Join(cc.Managers, ", ")
		}
		desc = strings.ReplaceAll(desc+" ("+where+")", "\n", " ")
		b.WriteString("\n  " + padRight(cc.Key, 18) + desc)
	}
	return b.String()
}
