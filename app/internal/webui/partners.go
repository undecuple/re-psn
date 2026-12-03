package webui

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/undecuple/re-psn/app/internal/servers"
	"github.com/undecuple/re-psn/app/internal/tui"
)

const (
	partnerActivity = 15 * time.Second
	partnerFloor    = 15 * time.Second
	partnerInterval = 30 * time.Second
	partnerJitter   = 5 * time.Second
	partnerSlow     = 60 * time.Second
	partnerStale    = 2 * time.Minute
)

var partnerBackoff = [...]time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute}

// PartnerFeed is the last good public room feed for a watched saved server.
type PartnerFeed struct {
	Name      string            `json:"name"`
	Server    string            `json:"server"`
	StatusURL string            `json:"status_url"`
	Status    string            `json:"status"`
	CheckedAt int64             `json:"checked_at"`
	Clients   int               `json:"clients"`
	Rooms     []tui.PartnerRoom `json:"rooms"`
	More      bool              `json:"more"`
}

// partnerTarget is the shared schedule and last answer of one status URL.
// Every watched entry with that URL reads it, so a page is asked once per turn.
type partnerTarget struct {
	watchers int
	good     tui.PartnerFeed
	goodAt   time.Time
	next     time.Time
	failures int
}

type partnerAttempt struct {
	target   *partnerTarget
	earliest time.Time
	cancel   context.CancelFunc
}

// The store mutex guards the watched set and the scheduler's state together.
// A target with no watching entry left is dropped and its request cancelled.
// That request still owns the URL's slot until it returns, and its start time
// still enforces the floor.
type partnerPoller struct {
	store    *serverStore
	watches  map[string]servers.Entry  // saved entry key
	targets  map[string]*partnerTarget // status URL of watched entries
	attempts map[string]partnerAttempt // status URL
	lastRead time.Time
	active   int
	wake     chan struct{}
	workers  sync.WaitGroup
	now      func() time.Time
	jitter   func() time.Duration
	fetch    func(context.Context, string) (tui.PartnerFeed, error)
}

func newPartnerPoller(store *serverStore) *partnerPoller {
	p := &partnerPoller{
		store: store, watches: make(map[string]servers.Entry), targets: make(map[string]*partnerTarget),
		attempts: make(map[string]partnerAttempt), wake: make(chan struct{}, 1),
		now: time.Now, jitter: func() time.Duration { return time.Duration(rand.Int64N(int64(partnerJitter) + 1)) },
		fetch: tui.FetchPartnerRooms,
	}
	p.updateEntries()
	return p
}

func (p *partnerPoller) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *partnerPoller) pageRead() {
	p.store.mu.Lock()
	p.lastRead = p.now()
	p.store.mu.Unlock()
	p.signal()
}

// updateEntries runs at initialization and under the store mutex after a successful save.
func (p *partnerPoller) updateEntries() {
	for key, old := range p.watches {
		i := p.store.list.Index(key)
		if i >= 0 && p.store.list.Entries[i] == old {
			continue
		}
		delete(p.watches, key)
		url := old.StatusURL
		target := p.targets[url]
		if target.watchers--; target.watchers > 0 {
			continue
		}
		delete(p.targets, url)
		if attempt := p.attempts[url]; attempt.target == target && attempt.cancel != nil {
			attempt.cancel()
		}
	}
	for _, e := range p.store.list.Entries {
		if !e.Partner {
			continue
		}
		key := servers.Key(e)
		if _, ok := p.watches[key]; ok {
			continue
		}
		p.watches[key] = e
		target := p.targets[e.StatusURL]
		if target == nil {
			target = &partnerTarget{}
			p.targets[e.StatusURL] = target
		}
		target.watchers++
	}
	p.signal()
}

func (p *partnerPoller) run(ctx context.Context) {
	defer p.workers.Wait()
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for ctx.Err() == nil {
		var alarm <-chan time.Time
		if next := p.schedule(ctx); !next.IsZero() {
			timer.Reset(next.Sub(p.now()))
			alarm = timer.C
		}
		select {
		case <-ctx.Done():
		case <-p.wake:
		case <-alarm:
		}
		timer.Stop()
	}
}

func (p *partnerPoller) schedule(ctx context.Context) time.Time {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	now := p.now()
	expires := p.lastRead.Add(partnerActivity)
	for url, attempt := range p.attempts {
		if attempt.cancel != nil && !now.Before(expires) {
			attempt.cancel()
		}
		if attempt.cancel == nil && !now.Before(attempt.earliest) {
			delete(p.attempts, url)
		}
	}
	if p.lastRead.IsZero() || !now.Before(expires) || ctx.Err() != nil {
		return time.Time{}
	}
	type duePoll struct {
		url string
		at  time.Time
	}
	var pending []duePoll
	seen := make(map[string]bool)
	for _, e := range p.store.list.Entries {
		if !e.Partner || seen[e.StatusURL] {
			continue
		}
		seen[e.StatusURL] = true
		attempt := p.attempts[e.StatusURL]
		if attempt.cancel == nil {
			at := p.targets[e.StatusURL].next
			if at.Before(attempt.earliest) {
				at = attempt.earliest
			}
			pending = append(pending, duePoll{e.StatusURL, at})
		}
	}
	if len(pending) == 0 && p.active == 0 {
		return time.Time{}
	}
	// Start the longest-waiting status pages first if there are more than four.
	slices.SortStableFunc(pending, func(a, b duePoll) int { return a.at.Compare(b.at) })
	for _, job := range pending {
		if p.active == checkParallel || ctx.Err() != nil {
			break
		}
		if now.Before(job.at) {
			if job.at.Before(expires) {
				return job.at
			}
			break
		}
		p.start(ctx, job.url)
	}
	return expires
}

// start reserves a slot while the caller holds the store mutex.
func (p *partnerPoller) start(parent context.Context, url string) {
	ctx, cancel := context.WithCancel(parent)
	target := p.targets[url]
	fetch := p.fetch
	p.attempts[url] = partnerAttempt{target: target, cancel: cancel}
	p.active++
	p.workers.Go(func() {
		p.store.mu.Lock()
		started := p.now()
		if !started.Before(p.lastRead.Add(partnerActivity)) {
			cancel()
		}
		p.store.mu.Unlock()

		var result tui.PartnerFeed
		var err error
		var earliest time.Time
		if ctx.Err() == nil {
			earliest = started.Add(partnerFloor)
			result, err = fetch(ctx, url)
		}
		p.store.mu.Lock()
		defer p.store.mu.Unlock()
		checked := p.now()
		if ctx.Err() == nil && p.targets[url] == target && checked.Before(p.lastRead.Add(partnerActivity)) {
			if err != nil {
				target.failures = min(target.failures+1, len(partnerBackoff))
				target.next = checked.Add(partnerBackoff[target.failures-1])
			} else {
				delay := partnerSlow
				if target.goodAt.IsZero() || target.failures != 0 || !reflect.DeepEqual(target.good, result) {
					delay = partnerInterval + p.jitter()
				}
				target.next = started.Add(delay)
				target.good, target.goodAt, target.failures = result, checked, 0
			}
		}
		cancel()
		p.attempts[url] = partnerAttempt{earliest: earliest}
		p.active--
		p.signal()
	})
}

func (p *partnerPoller) view() []PartnerFeed {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	now := p.now()
	out := []PartnerFeed{}
	for _, e := range p.store.list.Entries {
		if !e.Partner {
			continue
		}
		target := p.targets[e.StatusURL]
		feed := PartnerFeed{Name: e.Name, Server: e.Server, StatusURL: e.StatusURL, Status: "not_checked", Rooms: []tui.PartnerRoom{}}
		if !target.goodAt.IsZero() {
			feed.Status = "reachable"
			if now.Sub(target.goodAt) > partnerStale {
				feed.Status = "out_of_date"
			}
			feed.CheckedAt = target.goodAt.UnixMilli()
			feed.Clients, feed.More = target.good.Clients, target.good.More
			if len(target.good.Rooms) > 0 {
				feed.Rooms = target.good.Rooms
			}
		} else if target.failures > 0 {
			feed.Status = "unavailable"
		}
		out = append(out, feed)
	}
	return out
}

// Several full feeds can exceed the existing app snapshot limit together.
// Keep their metadata and as many complete rooms as fit in the response.
func marshalStateWithRoomBudget(state State, limit int) ([]byte, error) {
	feeds := state.Partners
	state.Partners = slices.Clone(feeds)
	for i := range state.Partners {
		state.Partners[i].Rooms = []tui.PartnerRoom{}
	}
	b, err := json.Marshal(state)
	if err != nil || len(b) > limit {
		return b, err
	}
	remaining := limit - len(b)
	for i, feed := range feeds {
		count := 0
		for _, room := range feed.Rooms {
			row, err := json.Marshal(room)
			if err != nil {
				return nil, err
			}
			size := len(row)
			if count > 0 {
				size++ // comma between rooms
			}
			if size > remaining {
				break
			}
			count++
			remaining -= size
		}
		if count > 0 {
			state.Partners[i].Rooms = feed.Rooms[:count]
		}
		state.Partners[i].More = feed.More || count < len(feed.Rooms)
	}
	return json.Marshal(state)
}
