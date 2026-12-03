package tui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode"
)

const (
	partnerStatusTimeout = 3 * time.Second
	maxPartnerBody       = 256 << 10
	maxPartnerRooms      = 100
	maxPartnerMembers    = 16
)

var errPartnerStatus = errors.New("Not available")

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
	Age     string   `json:"age"`
}

// FetchPartnerRooms reads one public room feed without credentials.
func FetchPartnerRooms(ctx context.Context, statusURL string) (PartnerFeed, error) {
	endpoint, err := statusEndpoint(statusURL)
	if err != nil {
		return PartnerFeed{}, errPartnerStatus
	}
	ctx, cancel := context.WithTimeout(ctx, partnerStatusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return PartnerFeed{}, errPartnerStatus
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "re-psn-app")
	c := newStatusHTTPClient()
	defer c.CloseIdleConnections()
	res, err := c.Do(req)
	if err != nil {
		return PartnerFeed{}, errPartnerStatus
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return PartnerFeed{}, errPartnerStatus
	}
	mediaType, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return PartnerFeed{}, errPartnerStatus
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxPartnerBody+1))
	if err != nil || len(body) > maxPartnerBody {
		return PartnerFeed{}, errPartnerStatus
	}
	return decodePartnerRooms(body)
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
			ID      uint64   `json:"id"`
			Title   string   `json:"title"`
			Label   string   `json:"label"`
			Max     int      `json:"max"`
			Members []string `json:"members"`
			Age     string   `json:"age"`
		}
		if err := rooms.Decode(&row); err != nil || row.Max < 1 || row.Max > 255 {
			return PartnerFeed{}, errPartnerStatus
		}
		// Count before capping the names kept for display.
		current := min(len(row.Members), row.Max)
		members := make([]string, min(current, maxPartnerMembers))
		for i := range members {
			members[i] = partnerText(row.Members[i], 64)
		}
		feed.Rooms = append(feed.Rooms, PartnerRoom{
			ID: row.ID, Title: partnerText(row.Title, 64), Label: partnerText(row.Label, 64),
			Max: row.Max, Current: current, Members: members, Age: partnerText(row.Age, 32),
		})
	}
	feed.More = rooms.More()
	return feed, nil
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
