package tui

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Config is the "tui" section of ~/.config/moorage/config.json.
type Config struct {
	Theme  string            `json:"theme,omitempty"`  // default | high-contrast | no-color
	Colors map[string]string `json:"colors,omitempty"` // name -> "#rrggbb"
	Keys   map[string]string `json:"keys,omitempty"`   // action -> one character
}

var defaultKeys = map[string]rune{
	"move-down": 'j', "move-up": 'k', "filter": '/', "host": 'H',
	"up": 'u', "down": 'd', "restart": 'r', "stop": 's', "pull": 'p', "update": 'U',
	"refresh": 'R', "assistant": 'a', "help": '?', "quit": 'q',
}

var (
	// keyMap turns a pressed character into the one the model understands, 0 = nothing.
	keyMap       = map[rune]rune{}
	keyNames     = maps.Clone(defaultKeys) // action -> key shown in help and footer
	startWarning string
)

var colorVars = map[string]*string{
	"foam": &fgFoam, "mist": &fgMist, "haze": &fgHaze, "buoy": &fgBuoy,
	"green": &fgGreen, "amber": &fgAmber, "red": &fgRed, "selection": &bgSel, "bar": &bgBar,
}

var calmHarbor = func() map[string]string {
	m := map[string]string{}
	for name, v := range colorVars {
		m[name] = *v
	}
	return m
}()

// Configure applies theme and keys; problems show in the footer and defaults stay.
func Configure(c *Config) {
	for name, v := range colorVars {
		*v = calmHarbor[name]
	}
	keyMap, keyNames, startWarning = map[rune]rune{}, maps.Clone(defaultKeys), ""
	if c == nil {
		return
	}
	var bad []string
	switch c.Theme {
	case "", "default":
	case "high-contrast":
		for name, hex := range map[string]string{"foam": "#ffffff", "mist": "#ffffff", "haze": "#d0d0d0", "buoy": "#00ffff",
			"green": "#00ff00", "amber": "#ffff00", "red": "#ff5555", "selection": "#005faf", "bar": "#000000"} {
			setColor(name, hex)
		}
	case "no-color":
		for _, v := range colorVars {
			*v = ""
		}
		bgSel = ansiReverse
	default:
		bad = append(bad, "unknown theme "+c.Theme)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Colors)) {
		if c.Theme != "no-color" && !setColor(name, c.Colors[name]) {
			bad = append(bad, "bad color "+name)
		}
	}
	if err := setKeys(c.Keys); err != nil {
		bad = append(bad, err.Error()+", default keys used")
	}
	if len(bad) > 0 {
		startWarning = "config: " + strings.Join(bad, "; ")
	}
}

func setColor(name, hex string) bool {
	v, ok := colorVars[name]
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if !ok || err != nil || len(strings.TrimPrefix(hex, "#")) != 6 {
		return false
	}
	layer := 38
	if name == "selection" || name == "bar" {
		layer = 48
	}
	*v = fmt.Sprintf("\x1b[%d;2;%d;%d;%dm", layer, n>>16, n>>8&0xff, n&0xff)
	return true
}

func setKeys(keys map[string]string) error {
	names := maps.Clone(defaultKeys)
	for action, k := range keys {
		r := []rune(k)
		if _, ok := names[action]; !ok {
			return fmt.Errorf("unknown action %s", action)
		}
		// 1-5 switch tabs and Space pauses a check
		if len(r) != 1 || !unicode.IsPrint(r[0]) || strings.ContainsRune(" 12345", r[0]) {
			return fmt.Errorf("key of %s must be one character, not a space or 1-5", action)
		}
		names[action] = r[0]
	}
	used := map[rune]string{}
	for _, action := range slices.Sorted(maps.Keys(names)) {
		if other, dup := used[names[action]]; dup {
			return fmt.Errorf("%s and %s share a key", other, action)
		}
		used[names[action]] = action
	}
	for action, r := range names {
		if def := defaultKeys[action]; r != def {
			keyMap[r] = def
			if _, taken := used[def]; !taken {
				keyMap[def] = 0
			}
		}
	}
	keyNames = names
	return nil
}

func translate(r rune) rune {
	if d, ok := keyMap[r]; ok {
		return d
	}
	return r
}

func key(action string) string { return string(keyNames[action]) }
