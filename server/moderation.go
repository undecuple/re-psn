package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	moderationBanCap     = 1024
	moderationBanFileCap = moderationBanCap * 128
	defaultBanSeconds    = 24 * 60 * 60
	maxBanSeconds        = 30 * defaultBanSeconds
)

// moderation is nil unless actions are enabled. Server.mu guards both fields.
type moderation struct {
	bans  map[banTarget]int64 // Unix expiry in seconds
	kicks uint64
}

type banTarget struct {
	kind  string
	value string
}

// addressBan is the target for a source address: an IPv4 address exactly, or the whole /64 of an IPv6 address, the same
// unit the per-address connection limit counts (addrLimitKey). An IPv4-mapped address is its IPv4 address.
func addressBan(addr netip.Addr) banTarget {
	return banTarget{"address", addrLimitKey(addr)}
}

// unbannableAddress reports an address a ban must not name, since it could lock out local players or a local proxy:
// unspecified, loopback, multicast and link-local ones, in any IPv4-mapped spelling. An IPv6 ban covers its /64, so the
// network's own first address (::) is checked too.
func unbannableAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	check := func(a netip.Addr) bool {
		return a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() || a.IsLinkLocalUnicast()
	}
	if check(addr) {
		return true
	}
	if addr.Is6() {
		p, _ := addr.Prefix(64)
		return check(p.Addr())
	}
	return false
}

func parseBanTarget(kind, value string) (banTarget, bool) {
	switch kind {
	case "address":
		addr, err := netip.ParseAddr(value)
		if err == nil && addr.Zone() == "" {
			return addressBan(addr), true
		}
		// the stored form of an IPv6 ban: its /64, as written by addressBan
		if p, err := netip.ParsePrefix(value); err == nil && p.Bits() == 64 && p.Addr().Is6() && !p.Addr().Is4In6() && p == p.Masked() {
			return banTarget{kind, p.String()}, true
		}
	case "subject":
		if validSub(value) {
			return banTarget{kind, value}, true
		}
	}
	return banTarget{}, false
}

func (m *moderation) banned(target banTarget, now int64) bool {
	return m != nil && m.bans[target] > now
}

type moderationTargetBody struct {
	Address string `json:"address"`
	Subject string `json:"subject"`
}

// target parses an API target. The API takes a single address, while the ban file also takes an IPv6 /64.
func (b moderationTargetBody) target() (banTarget, netip.Addr, bool) {
	if b.Address == "" {
		target, ok := parseBanTarget("subject", b.Subject)
		return target, netip.Addr{}, ok
	}
	addr, err := netip.ParseAddr(b.Address)
	if err != nil || addr.Zone() != "" || b.Subject != "" {
		return banTarget{}, netip.Addr{}, false
	}
	return addressBan(addr), addr, true
}

type adminBanEntry struct {
	Kind             string `json:"kind"`
	Target           string `json:"target"`
	ExpiresInSeconds int64  `json:"expires_in_seconds"`
}

func (a *adminServer) bans(w http.ResponseWriter, r *http.Request) {
	// Writers publish a new map after saving, so this one stays immutable after releasing the lock.
	a.s.mu.Lock()
	bans := a.moderation.bans
	a.s.mu.Unlock()
	now := a.now().Unix()
	st := struct {
		Schema int             `json:"schema"`
		Bans   []adminBanEntry `json:"bans"`
	}{Schema: 1, Bans: make([]adminBanEntry, 0, len(bans))}
	for target, expiry := range bans {
		if expiry > now {
			st.Bans = append(st.Bans, adminBanEntry{target.kind, target.value, expiry - now})
		}
	}
	slices.SortFunc(st.Bans, func(a, b adminBanEntry) int {
		if a.Kind != b.Kind {
			return strings.Compare(a.Kind, b.Kind)
		}
		return strings.Compare(a.Target, b.Target)
	})
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}

// loadModerationBans checks every record, including expired ones, before discarding expired entries.
func loadModerationBans(path string, now time.Time) (map[banTarget]int64, error) {
	data, err := readAdminFile(path, "admin ban file", moderationBanFileCap, true)
	if err != nil {
		return nil, err
	}
	bans := map[banTarget]int64{}
	if len(data) == 0 {
		return bans, nil
	}
	lines := strings.TrimSuffix(string(data), "\n")
	for n := 1; ; n++ {
		line, rest, more := strings.Cut(lines, "\n")
		kind, fields, _ := strings.Cut(line, " ")
		value, end, _ := strings.Cut(fields, " ")
		target, ok := parseBanTarget(kind, value)
		expiry, err := strconv.ParseInt(end, 10, 64)
		if n > moderationBanCap || !ok || value != target.value || err != nil || end != strconv.FormatInt(expiry, 10) ||
			expiry <= 0 || expiry > now.Unix()+maxBanSeconds || bans[target] != 0 {
			return nil, fmt.Errorf("invalid admin ban file at line %d", n)
		}
		bans[target] = expiry
		if !more {
			break
		}
		lines = rest
	}
	for target, expiry := range bans {
		if expiry <= now.Unix() {
			delete(bans, target)
		}
	}
	return bans, nil
}

func saveModerationBans(path string, bans map[banTarget]int64) error {
	lines := make([]string, 0, len(bans))
	for target, expiry := range bans {
		lines = append(lines, fmt.Sprintf("%s %s %d\n", target.kind, target.value, expiry))
	}
	slices.Sort(lines)
	f, err := os.CreateTemp(filepath.Dir(path), ".bans-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o600); err == nil {
		_, err = f.WriteString(strings.Join(lines, ""))
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(f.Name(), path)
}

// replaceModerationBans publishes a saved or reloaded list and closes matching live player connections.
func (a *adminServer) replaceModerationBans(bans map[banTarget]int64) {
	s := a.s
	s.mu.Lock()
	defer s.mu.Unlock()
	m := a.moderation
	m.bans = bans
	now := a.now().Unix()
	for _, c := range s.clients {
		if m.banned(addressBan(c.addr), now) || m.banned(banTarget{"subject", c.sub}, now) {
			c.stopOutput()
		}
	}
}

func (a *adminServer) moderate(w http.ResponseWriter, r *http.Request, token *[sha256.Size]byte) {
	var userID uint32
	var target banTarget
	seconds := int64(defaultBanSeconds)
	unban := r.URL.Path == "/admin/v1/unban"
	if r.URL.Path == "/admin/v1/kick" {
		var body struct {
			UserID uint32 `json:"user_id"`
		}
		if !readModerationBody(w, r, &body) {
			return
		}
		userID = body.UserID
		if userID == 0 {
			http.Error(w, "user_id is required", http.StatusBadRequest)
			return
		}
	} else {
		var body struct {
			moderationTargetBody
			Seconds *int64 `json:"expires_in_seconds"`
		}
		var dst any = &body
		if unban {
			dst = &body.moderationTargetBody
		}
		if !readModerationBody(w, r, dst) {
			return
		}
		parsed, addr, ok := body.target()
		if !ok {
			http.Error(w, "supply one valid address or subject", http.StatusBadRequest)
			return
		}
		target = parsed
		if !unban && addr.IsValid() && unbannableAddress(addr) {
			http.Error(w, "that address cannot be banned (unspecified, loopback, multicast or link-local)", http.StatusBadRequest)
			return
		}
		if body.Seconds != nil {
			seconds = *body.Seconds
		}
		if seconds < 1 || seconds > maxBanSeconds {
			http.Error(w, "expiry is outside the allowed range", http.StatusBadRequest)
			return
		}
	}

	a.changeMu.Lock()
	defer a.changeMu.Unlock()
	// The token might have rotated while the caller sent the body.
	if !sameAdminToken(token, a.tokens.Load().write) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s := a.s
	m := a.moderation
	if userID != 0 {
		s.mu.Lock()
		c := s.clients[userID]
		if c == nil || c.outputClosed() {
			s.mu.Unlock()
			http.Error(w, "connection not found", http.StatusNotFound)
			return
		}
		c.stopOutput()
		m.kicks++
		s.mu.Unlock()
		s.log.Info("moderation action", "kind", "kick", "id", subTag("kick:"+strconv.FormatUint(uint64(userID), 10)))
	} else {
		now := a.now().Unix()
		if unban && !m.banned(target, now) {
			http.Error(w, "ban not found", http.StatusNotFound)
			return
		}
		bans := make(map[banTarget]int64, len(m.bans))
		// changeMu keeps the current map immutable while the file is written. Publish only after rename succeeds.
		for entry, expiry := range m.bans {
			if expiry > now {
				bans[entry] = expiry
			}
		}
		if unban {
			delete(bans, target)
		} else {
			bans[target] = now + seconds
		}
		if len(bans) > moderationBanCap {
			http.Error(w, "ban list is full", http.StatusConflict)
			return
		}
		if err := saveModerationBans(a.banPath, bans); err != nil {
			http.Error(w, "could not save ban list", http.StatusInternalServerError)
			return
		}
		kind := "ban_"
		if unban {
			s.mu.Lock()
			m.bans = bans
			s.mu.Unlock()
			kind = "unban_"
		} else {
			a.replaceModerationBans(bans)
		}
		s.log.Info("moderation action", "kind", kind+target.kind, "id", subTag(target.kind+":"+target.value))
	}
	w.WriteHeader(http.StatusNoContent)
}

func readModerationBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	data, err := io.ReadAll(r.Body) // capped by the admin handler
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		http.Error(w, "request body is too large", http.StatusRequestEntityTooLarge)
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err != nil || d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	return true
}
