package tui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	partnerStatusTimeout = 3 * time.Second
	partnerFallbackTTL   = 10 * time.Minute
	maxPartnerFallbacks  = 64 // the most saved servers a list may hold
	maxPartnerBody       = 256 << 10
	maxPartnerRooms      = 100
	maxPartnerMembers    = 16
)

var errPartnerStatus = errors.New("Not available")

var partnerRooms = partnerRoomsReader{now: time.Now}

type partnerRoomsReader struct {
	now        func() time.Time
	mu         sync.Mutex
	statsUntil map[string]time.Time // /api/rooms URL that answered 404; at most maxPartnerFallbacks
}

// PartnerFeed contains the public rooms from one status response.
type PartnerFeed struct {
	Version string
	Clients int
	Rooms   []PartnerRoom
	More    bool
}

// PartnerRoom is the subset of a public room kept by the reader.
type PartnerRoom struct {
	ID      uint64   `json:"id"`
	Title   string   `json:"title"`
	Label   string   `json:"label"`
	Max     int      `json:"max"`
	Current int      `json:"current"`
	Members []string `json:"members"`
	// Tags and SignedIn are parallel to Members: the server's display tag (4 lowercase hex characters, otherwise "") and
	// whether it says the player signed in. Empty from a server before display tags.
	Tags     []string `json:"tags,omitempty"`
	SignedIn []bool   `json:"signed_in,omitempty"`
	Age      string   `json:"age"`
	// Compat is the room's compatibility key (the game's build and mods, opaque), at most 64 characters; empty for none.
	Compat string `json:"compat_key,omitempty"`
}

// FetchPartnerRooms reads one public room feed without credentials.
func FetchPartnerRooms(ctx context.Context, statusURL string) (PartnerFeed, error) {
	return partnerRooms.fetch(ctx, statusURL)
}

func partnerRoomsEndpoints(address string) (string, string, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", "", errPartnerStatus
	}
	base := strings.TrimRight(u.Path, "/")
	if prefix, found := strings.CutSuffix(base, "/api/rooms"); found {
		base = prefix
	} else {
		base = strings.TrimSuffix(base, "/api/stats")
	}
	// Let net/url encode the normalized decoded path.
	u.RawPath = ""
	u.Path = base + "/api/rooms"
	rooms := u.String()
	u.Path = base + "/api/stats"
	return rooms, u.String(), nil
}

// pruneLocked drops expired entries. The caller holds r.mu.
func (r *partnerRoomsReader) pruneLocked(now time.Time) {
	for url, until := range r.statsUntil {
		if !now.Before(until) {
			delete(r.statsUntil, url)
		}
	}
}

func (r *partnerRoomsReader) useStats(rooms string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(r.now())
	_, ok := r.statsUntil[rooms]
	return ok
}

func (r *partnerRoomsReader) rememberNotFound(rooms string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if r.statsUntil == nil {
		r.statsUntil = make(map[string]time.Time)
	}
	r.pruneLocked(now)
	if _, ok := r.statsUntil[rooms]; !ok && len(r.statsUntil) >= maxPartnerFallbacks {
		// Full: forget the entry that would expire first. It only costs one extra /api/rooms request.
		var oldest string
		for url, until := range r.statsUntil {
			if oldest == "" || until.Before(r.statsUntil[oldest]) {
				oldest = url
			}
		}
		delete(r.statsUntil, oldest)
	}
	r.statsUntil[rooms] = now.Add(partnerFallbackTTL)
}

func (r *partnerRoomsReader) fetch(ctx context.Context, statusURL string) (PartnerFeed, error) {
	rooms, stats, err := partnerRoomsEndpoints(statusURL)
	if err != nil {
		return PartnerFeed{}, errPartnerStatus
	}
	ctx, cancel := context.WithTimeout(ctx, partnerStatusTimeout)
	defer cancel()
	c := newStatusHTTPClient()
	defer c.CloseIdleConnections()
	// Remembered by the normalized /api/rooms URL, so saved URLs naming the same page share one entry.
	if !r.useStats(rooms) {
		feed, notFound, err := fetchPartnerFeed(ctx, c, rooms)
		if !notFound {
			return feed, err
		}
		r.rememberNotFound(rooms)
	}
	feed, _, err := fetchPartnerFeed(ctx, c, stats)
	return feed, err
}

func fetchPartnerFeed(ctx context.Context, c *http.Client, endpoint string) (feed PartnerFeed, notFound bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return PartnerFeed{}, false, errPartnerStatus
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "re-psn-app")
	res, err := c.Do(req)
	if err != nil {
		return PartnerFeed{}, false, errPartnerStatus
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return PartnerFeed{}, res.StatusCode == http.StatusNotFound, errPartnerStatus
	}
	mediaType, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return PartnerFeed{}, false, errPartnerStatus
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxPartnerBody+1))
	if err != nil || len(body) > maxPartnerBody {
		return PartnerFeed{}, false, errPartnerStatus
	}
	feed, err = decodePartnerRooms(body)
	return feed, false, err
}

func decodePartnerRooms(body []byte) (PartnerFeed, error) {
	var wire struct {
		Version string          `json:"version"`
		Clients int             `json:"clients"`
		Rooms   json.RawMessage `json:"rooms"`
	}
	if json.Unmarshal(body, &wire) != nil || wire.Clients < 0 || wire.Clients > 1_000_000 {
		return PartnerFeed{}, errPartnerStatus
	}
	rooms := json.NewDecoder(strings.NewReader(string(wire.Rooms)))
	if start, err := rooms.Token(); err != nil || start != json.Delim('[') {
		return PartnerFeed{}, errPartnerStatus
	}
	feed := PartnerFeed{
		Version: partnerText(wire.Version, 32),
		Clients: wire.Clients,
		Rooms:   []PartnerRoom{},
	}
	// Unmarshal already checked the syntax of the entire array. Decode fields
	// only for the rooms that can be kept.
	for len(feed.Rooms) < maxPartnerRooms && rooms.More() {
		var row struct {
			ID       uint64   `json:"id"`
			Title    string   `json:"title"`
			Label    string   `json:"label"`
			Max      int      `json:"max"`
			Members  []string `json:"members"`
			Tags     []string `json:"tags"`
			SignedIn []bool   `json:"signed_in"`
			Age      string   `json:"age"`
			Compat   string   `json:"compat_key"`
		}
		if err := rooms.Decode(&row); err != nil || row.Max < 1 || row.Max > 255 {
			return PartnerFeed{}, errPartnerStatus
		}
		// Count before capping the names kept for display.
		current := min(len(row.Members), row.Max)
		members := make([]string, min(current, maxPartnerMembers))
		var tags []string
		var signed []bool
		if len(row.Tags) > 0 || len(row.SignedIn) > 0 {
			tags, signed = make([]string, len(members)), make([]bool, len(members))
		}
		for i := range members {
			members[i] = partnerName(row.Members[i])
			if tags != nil {
				if i < len(row.Tags) {
					tags[i] = DisplayTag(row.Tags[i])
				}
				signed[i] = i < len(row.SignedIn) && row.SignedIn[i]
			}
		}
		feed.Rooms = append(feed.Rooms, PartnerRoom{
			ID: row.ID, Title: partnerText(row.Title, 64), Label: partnerText(row.Label, 64),
			Max: row.Max, Current: current, Members: members, Tags: tags, SignedIn: signed, Age: partnerText(row.Age, 32),
			Compat: partnerText(row.Compat, 64),
		})
	}
	feed.More = rooms.More()
	return feed, nil
}

// partnerName keeps a member's name as the server sent it, cut to 64 bytes at a character boundary (a server's names are at
// most 16 bytes). Nothing is deleted: app.js shows it by the display rule (DisplayName), where every character outside the
// PSN online ID set shows as "?", so a hidden or reordering character is seen, not dropped.
func partnerName(s string) string {
	if len(s) <= 64 {
		return s
	}
	r := []rune(s)
	for len(string(r)) > 64 {
		r = r[:len(r)-1]
	}
	return string(r)
}

func partnerText(s string, limit int) string {
	var text strings.Builder
	for _, r := range s {
		// Cc, Cf (bidi, zero-width, soft hyphen, BOM, tags) and the line and paragraph separators.
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			continue
		}
		if text.Len()+len(string(r)) > limit {
			break
		}
		text.WriteRune(r)
	}
	return text.String()
}
