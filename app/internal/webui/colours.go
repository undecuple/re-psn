package webui

import (
	"errors"
	"net/http"

	"github.com/undecuple/re-psn/app/internal/config"
)

// ColourSet is one mode's colours by slot name (background, surface, text, muted, accent, good, warn, bad).
type ColourSet map[string]string

// ColourView is what the page needs for its Colours section: the colours in use per mode (saved values, with the
// default for any slot that is unset or not #rrggbb) and the defaults, for Reset and for the preview.
type ColourView struct {
	Dark     ColourSet            `json:"dark"`
	Light    ColourSet            `json:"light"`
	Defaults map[string]ColourSet `json:"defaults"`
}

func colourSet(c config.Colours, mode config.Theme) ColourSet {
	out := ColourSet{}
	for _, slot := range config.ColourSlots {
		out[slot] = c[config.ColourIndex(mode, slot)]
	}
	return out
}

func colourView(saved config.Colours) ColourView {
	r := saved.Resolved()
	return ColourView{Dark: colourSet(r, config.ThemeDark), Light: colourSet(r, config.ThemeLight),
		Defaults: map[string]ColourSet{"dark": colourSet(config.DefaultColours, config.ThemeDark), "light": colourSet(config.DefaultColours, config.ThemeLight)}}
}

// colourSlots is the request shape of one mode: every slot optional, nothing else allowed.
type colourSlots struct {
	Background string `json:"background"`
	Surface    string `json:"surface"`
	Text       string `json:"text"`
	Muted      string `json:"muted"`
	Accent     string `json:"accent"`
	Good       string `json:"good"`
	Warn       string `json:"warn"`
	Bad        string `json:"bad"`
}

func (c colourSlots) list() [len(config.ColourSlots)]string {
	return [...]string{c.Background, c.Surface, c.Text, c.Muted, c.Accent, c.Good, c.Warn, c.Bad}
}

// coloursFrom turns a request into stored colours. A slot that is missing, empty or not #rrggbb falls back to its
// default, and a value equal to the default is left unset, so it follows the preset.
func coloursFrom(dark, light colourSlots) config.Colours {
	var c config.Colours
	for m, set := range [...]colourSlots{dark, light} {
		for s, v := range set.list() {
			c[m*len(config.ColourSlots)+s] = v
		}
	}
	return c.Stored()
}

// saveColours handles /api/colours: the person's custom colours for dark and light, saved in the settings file.
// Nothing is fetched; the reply is the state, as for any other action.
func (s *Server) saveColours(r *http.Request) error {
	var q struct {
		Dark  colourSlots `json:"dark"`
		Light colourSlots `json:"light"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	s.mu.Lock()
	next := *s.file
	s.mu.Unlock()
	next.Colours = coloursFrom(q.Dark, q.Light)
	if err := config.Save(s.opts.ConfigPath, &next); err != nil {
		return errors.New("App colours could not be saved")
	}
	s.mu.Lock()
	s.file = &next
	s.mu.Unlock()
	return nil
}
