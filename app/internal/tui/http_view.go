package tui

import (
	"fmt"
	"strings"
)

const maxHTTPDisplayRows = 100

func httpText(s string) string {
	r := []rune(clean(s))
	if len(r) > 128 {
		return string(r[:125]) + "..."
	}
	return string(r)
}

// CompatShort is a room's compatibility key as the app shows it: control characters removed and cut to its first 8
// characters. The key is opaque (often a hash of the game's build and mods), so 8 are enough to tell two apart.
func CompatShort(key string) string {
	r := []rune(clean(key))
	if len(r) > 8 {
		r = r[:8]
	}
	return string(r)
}

func (m Model) httpStats() *HTTPStats {
	if m.snap == nil || m.fetchErr != nil || m.snapQuery.StatusURL != m.set.StatusURL {
		return nil
	}
	return m.snap.HTTP
}

func (m Model) httpRoomLines(h *HTTPStats) []string {
	b := []string{m.st.strong.Render(fmt.Sprintf("%-10s %-14s %-8s %-10s %-8s %s", "ID", "Title", "Members", "Age", "Build", "Names"))}
	count, shown := 0, 0
	for _, r := range h.Rooms {
		if m.title != "" && r.Title != m.title {
			continue
		}
		count++
		if shown >= maxHTTPDisplayRows {
			continue
		}
		shown++
		build := CompatShort(r.Compat)
		if build == "" {
			build = "-"
		}
		b = append(b, m.st.text.Render(fmt.Sprintf("%-10d %-14s %-8s %-10s %-8s ", r.ID, httpText(r.Title), fmt.Sprintf("%d/%d", len(r.Members), r.Max), httpText(r.Age), build))+m.memberNames(r))
	}
	if count == 0 {
		b = append(b, m.st.text.Render("No public rooms match the title filter."))
	}
	return append(b, "", m.st.muted.Render(fmt.Sprintf("Showing %d of %d public rooms; full rooms are included. %d invite-only rooms are counted without names.", shown, count, h.Unlisted)))
}

// memberNames is a room's members for the terminal: each name by the display rule (DisplayName), with the signed-in mark or
// the display tag drawn in a style of its own, never as part of the name text, separated by commas.
func (m Model) memberNames(r HTTPRoom) string {
	tags, signed := r.MemberTags()
	parts := make([]string, len(r.Members))
	for i, name := range r.Members {
		parts[i] = m.st.text.Render(DisplayName(name))
		switch {
		case signed != nil && signed[i]:
			parts[i] += " " + m.st.good.Render("✓")
		case tags != nil && tags[i] != "":
			parts[i] += " " + m.st.muted.Render("·"+tags[i])
		}
	}
	return strings.Join(parts, m.st.text.Render(", "))
}

func (m Model) httpBoardLines(h *HTTPStats) []string {
	b := []string{m.st.strong.Render(fmt.Sprintf("%-14s %-10s %-8s %-16s %s", "Title", "Board", "Entries", "Leader", "Best"))}
	count, shown := 0, 0
	for _, r := range h.Boards {
		if m.title != "" && r.Title != m.title {
			continue
		}
		if m.board != "" && fmt.Sprint(r.Board) != m.board {
			continue
		}
		count++
		if shown >= maxHTTPDisplayRows {
			continue
		}
		shown++
		leader, best := "-", "-"
		if r.Entries > 0 {
			leader, best = DisplayName(r.Leader), fmt.Sprint(r.Best)
		}
		b = append(b, m.st.text.Render(fmt.Sprintf("%-14s %-10d %-8d %-16s %s", httpText(r.Title), r.Board, r.Entries, leader, best)))
	}
	if count == 0 {
		b = append(b, m.st.text.Render("No leaderboards match the title and board filters."))
	}
	return append(b, "", m.st.muted.Render(fmt.Sprintf("Showing %d of %d board summaries. HTTP shares each board's leader, not the full ranking.", shown, count)))
}
