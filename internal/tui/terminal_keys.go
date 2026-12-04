package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

type noMemoryShortcutMsg struct{}

// Bubble Tea v1 exposes unhandled CSI input through its formatted message.
// Decode modified keys here, before the overlay or text input handles them.
func normalizeTerminalKey(msg tea.Msg) tea.Msg {
	if _, ok := msg.(tea.KeyMsg); ok {
		return msg
	}
	value, ok := msg.(fmt.Stringer)
	if !ok {
		return msg
	}
	encoded := value.String()
	if !strings.HasPrefix(encoded, "?CSI[") || !strings.HasSuffix(encoded, "]?") {
		return msg
	}
	fields := strings.Fields(encoded[len("?CSI[") : len(encoded)-2])
	if len(fields) < 2 || len(fields) > 32 {
		return msg
	}
	var data strings.Builder
	for _, field := range fields {
		b, err := strconv.ParseUint(field, 10, 8)
		if err != nil {
			return msg
		}
		data.WriteByte(byte(b))
	}
	raw := data.String()
	params := strings.Split(raw[:len(raw)-1], ";")
	var keyField, modifierField string
	switch {
	case raw[len(raw)-1] == 'u' && len(params) <= 3:
		keyField = params[0]
		modifierField = "1"
		if len(params) > 1 {
			modifierField = params[1]
		}
	case raw[len(raw)-1] == '~' && len(params) == 3 && params[0] == "27":
		modifierField, keyField = params[1], params[2]
	default:
		return msg
	}
	keyCode, _, _ := strings.Cut(keyField, ":")
	modifiers, event, _ := strings.Cut(modifierField, ":")
	if event == "3" {
		return nil
	}
	code, err := strconv.Atoi(keyCode)
	mod, modErr := strconv.Atoi(modifiers)
	if err != nil || modErr != nil || code < 0 || code > utf8.MaxRune || mod < 1 {
		return msg
	}

	const shift, alt, ctrl = 1, 2, 4
	bits := (mod - 1) &^ (64 | 128) // Caps Lock and Num Lock.
	if bits&^(shift|alt|ctrl) != 0 {
		return msg
	}
	if bits == shift|ctrl && (code == 'k' || code == 'K') {
		return noMemoryShortcutMsg{}
	}

	km := tea.KeyMsg{Alt: bits&alt != 0}
	if bits&ctrl != 0 {
		switch c := unicode.ToLower(rune(code)); {
		case c >= 'a' && c <= 'z':
			km.Type = tea.KeyType(c - 'a' + 1)
			return km
		case c == ' ' || c == '@':
			km.Type = tea.KeyCtrlAt
			return km
		case c >= '[' && c <= '_':
			km.Type = tea.KeyType(c - '@')
			return km
		}
	}
	switch code {
	case 8, 127, 57347:
		km.Type = tea.KeyBackspace
	case 9, 57346:
		km.Type = tea.KeyTab
		if bits&shift != 0 {
			km.Type = tea.KeyShiftTab
		}
	case 13, 57345:
		km.Type = tea.KeyEnter
	case 27, 57344:
		km.Type = tea.KeyEscape
	case 57352:
		km.Type = tea.KeyUp
	case 57353:
		km.Type = tea.KeyDown
	default:
		if !unicode.IsPrint(rune(code)) || code >= 57344 && code <= 63743 {
			return msg
		}
		km.Type = tea.KeyRunes
		r := rune(code)
		if bits&shift != 0 {
			r = unicode.ToUpper(r)
		}
		km.Runes = []rune{r}
	}
	return km
}
