package config

import "math"

// The desktop app's custom colours live in the [colours] section, one key per mode and slot, such as
// dark_background = #101113. They are optional and lenient: a missing key, or a value that is not #rrggbb, never fails
// the file; Resolved gives the default for that slot instead.

// ColourSlots are the named colour slots, in the order the app shows them.
var ColourSlots = [...]string{"background", "surface", "text", "muted", "accent", "good", "warn", "bad"}

// ColourModes are the colour modes that have their own slots.
var ColourModes = [...]Theme{ThemeDark, ThemeLight}

// Colours holds one value per mode and slot: index ColourIndex(mode, slot). An empty value means unset.
type Colours [len(ColourModes) * len(ColourSlots)]string

// DefaultColours are the app's preset colours (app/internal/webui/assets/app.css), dark then light.
var DefaultColours = Colours{
	"#101113", "#161719", "#9f9e99", "#7a837c", "#a7d8b0", "#a7d8b0", "#d9c27e", "#ac7f7b",
	"#fbf1c7", "#f4e8be", "#654735", "#654735", "#4f3829", "#2f6b2a", "#7a4f00", "#4f3829",
}

// MinContrast is the lowest text contrast the app accepts without a warning (WCAG AA for normal text).
const MinContrast = 4.5

// ColourIndex is where mode's slot lives in Colours, or -1 for an unknown mode or slot.
func ColourIndex(mode Theme, slot string) int {
	for m, name := range ColourModes {
		if name != mode {
			continue
		}
		for s, n := range ColourSlots {
			if n == slot {
				return m*len(ColourSlots) + s
			}
		}
	}
	return -1
}

// colourKey is the settings file key of index i, such as dark_background.
func colourKey(i int) string {
	return string(ColourModes[i/len(ColourSlots)]) + "_" + ColourSlots[i%len(ColourSlots)]
}

// ValidColour reports whether v is a colour as #rrggbb (hex digits in either case).
func ValidColour(v string) bool {
	if len(v) != 7 || v[0] != '#' {
		return false
	}
	for _, c := range v[1:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// lower is ASCII lower case, enough for a valid colour.
func lower(v string) string {
	b := []byte(v)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// Resolved gives every slot a colour: a valid value in lower case, else the default for that slot.
func (c Colours) Resolved() Colours {
	out := DefaultColours
	for i, v := range c {
		if ValidColour(v) {
			out[i] = lower(v)
		}
	}
	return out
}

// Stored is what to write to the settings file: valid values in lower case that differ from the default; every
// other slot unset, so it follows the preset.
func (c Colours) Stored() Colours {
	var out Colours
	for i, v := range c.Resolved() {
		if v != DefaultColours[i] {
			out[i] = v
		}
	}
	return out
}

// Contrast is the WCAG contrast ratio of two #rrggbb colours, from 1 to 21. The same sums as contrast() in the
// app's app.js and the status page's status.js.
func Contrast(a, b string) float64 {
	x, y := luminance(a), luminance(b)
	return (math.Max(x, y) + .05) / (math.Min(x, y) + .05)
}

func luminance(c string) float64 {
	var ch [3]float64
	for i := range ch {
		v := float64(hexByte(c[1+2*i])<<4|hexByte(c[2+2*i])) / 255
		if v <= .04045 {
			ch[i] = v / 12.92
		} else {
			ch[i] = math.Pow((v+.055)/1.055, 2.4)
		}
	}
	return ch[0]*.2126 + ch[1]*.7152 + ch[2]*.0722
}

func hexByte(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return 0
}

// LowContrast lists the text slots of mode (text, muted, accent, good, warn, bad) that fall below MinContrast on its
// background or surface, as "slot on background" or "slot on surface", using the resolved colours.
func (c Colours) LowContrast(mode Theme) []string {
	r := c.Resolved()
	var out []string
	bg, sf := r[ColourIndex(mode, "background")], r[ColourIndex(mode, "surface")]
	for _, slot := range ColourSlots[2:] {
		v := r[ColourIndex(mode, slot)]
		if Contrast(v, bg) < MinContrast {
			out = append(out, slot+" on background")
		}
		if Contrast(v, sf) < MinContrast {
			out = append(out, slot+" on surface")
		}
	}
	return out
}
