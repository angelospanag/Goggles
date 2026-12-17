package library

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/angelospanag/goggles/internal/gog/gameplay"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

const oneUnlocked = `{"total_count":2,"items":[{"achievement_key":"a","date_unlocked":"2026-08-20T10:00:00Z"}]}`

// gameplayServer answers achievements and sessions with the given bodies; an empty one is a 500.
func gameplayServer(achievements, sessions string) *gogtest.Transport {
	return &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		body := sessions
		if strings.HasSuffix(req.URL.Path, "achievements") {
			body = achievements
		}
		if body == "" {
			return gogtest.JSON(500, `{"error":"boom"}`)
		}
		return gogtest.JSON(200, body)
	}}
}

func TestStatsAreFetchedThenCached(t *testing.T) {
	tr := gameplayServer(oneUnlocked, `{"time_sum": 120}`)
	cache := NewStatsCache(gameplay.New(tr.Client()))
	got := cache.Get(t.Context(), 1, 2)
	if got.AchievementsTotal != 2 || got.AchievementsUnlocked != 1 || !got.HasPlaytime ||
		got.PlaytimeMinutes != 120 {
		t.Errorf("stats %+v", got)
	}
	cache.Get(t.Context(), 1, 2)
	if tr.Calls() != 2 {
		t.Errorf("%d calls", tr.Calls())
	}
}

func TestStatsAreFetchedAgainAfterTenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := gameplayServer(`{"total_count":0,"items":[]}`, `{"time_sum": 120}`)
		cache := NewStatsCache(gameplay.New(tr.Client()))
		cache.Get(t.Context(), 1, 2)
		time.Sleep(10 * time.Minute)
		cache.Get(t.Context(), 1, 2)
		if tr.Calls() != 2 {
			t.Errorf("refetched at the limit: %d calls", tr.Calls())
		}
		time.Sleep(time.Second)
		cache.Get(t.Context(), 1, 2)
		if tr.Calls() != 4 {
			t.Errorf("not refetched: %d calls", tr.Calls())
		}
	})
}

func TestInvalidateRefetchesThatGameOnly(t *testing.T) {
	tr := gameplayServer(`{"total_count":0,"items":[]}`, `{"time_sum": 120}`)
	cache := NewStatsCache(gameplay.New(tr.Client()))
	cache.Get(t.Context(), 1, 2)
	cache.Get(t.Context(), 7, 2)
	cache.Invalidate(1)
	cache.Get(t.Context(), 1, 2)
	cache.Get(t.Context(), 7, 2)
	if tr.Calls() != 6 {
		t.Errorf("%d calls", tr.Calls())
	}
}

func TestStatsAreNotSharedBetweenUsers(t *testing.T) {
	tr := &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		switch {
		case strings.HasSuffix(req.URL.Path, "achievements"):
			return gogtest.JSON(200, `{"total_count":0,"items":[]}`)
		case strings.Contains(req.URL.Path, "/users/2/"):
			return gogtest.JSON(200, `{"time_sum": 120}`)
		}
		return gogtest.JSON(200, `{"time_sum": 5}`)
	}}
	cache := NewStatsCache(gameplay.New(tr.Client()))
	if a, b := cache.Get(
		t.Context(),
		1,
		2,
	), cache.Get(
		t.Context(),
		1,
		3,
	); a.PlaytimeMinutes != 120 ||
		b.PlaytimeMinutes != 5 {
		t.Errorf("minutes %d and %d", a.PlaytimeMinutes, b.PlaytimeMinutes)
	}
}

func TestAFetchWhereEverythingFailedIsNotCached(t *testing.T) {
	var failing atomic.Bool
	failing.Store(true)
	ok := gameplayServer(`{"total_count":0,"items":[]}`, `{"time_sum": 30}`)
	tr := &gogtest.Transport{Respond: func(req *http.Request, call int) *http.Response {
		if failing.Load() {
			return gogtest.JSON(500, `{"error":"boom"}`)
		}
		return ok.Respond(req, call)
	}}
	cache := NewStatsCache(gameplay.New(tr.Client()))
	if got := cache.Get(t.Context(), 1, 2); got.HasPlaytime {
		t.Errorf("stats %+v", got)
	}
	failing.Store(false)
	if got := cache.Get(t.Context(), 1, 2); got.PlaytimeMinutes != 30 {
		t.Errorf("retry %+v", got)
	}
}

func TestOneHalfFailingKeepsTheOther(t *testing.T) {
	got := NewStatsCache(
		gameplay.New(gameplayServer("", `{"time_sum": 60}`).Client()),
	).Get(t.Context(), 1, 2)
	if got.HasAchievements || !got.HasPlaytime || got.PlaytimeMinutes != 60 {
		t.Errorf("achievements failed: %+v", got)
	}
	got = NewStatsCache(
		gameplay.New(gameplayServer(oneUnlocked, "").Client()),
	).Get(t.Context(), 1, 2)
	if !got.HasAchievements || got.AchievementsUnlocked != 1 || got.HasPlaytime {
		t.Errorf("playtime failed: %+v", got)
	}
}

func TestNoMoreThanSixGamesAreFetchedAtOnce(t *testing.T) {
	var (
		mu       sync.Mutex
		inFlight int
		most     int
		release  = make(chan struct{})
	)
	tr := &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		mu.Lock()
		inFlight++
		most = max(most, inFlight)
		mu.Unlock()
		<-release
		mu.Lock()
		inFlight--
		mu.Unlock()
		return gogtest.JSON(200, `{"total_count":0,"items":[]}`)
	}}
	cache := NewStatsCache(gameplay.New(tr.Client()))
	var wg sync.WaitGroup
	for id := range int64(12) {
		wg.Go(func() { cache.Get(t.Context(), id, 1) })
	}
	// Six games, each with two requests, can be in flight; let them pile up, then release all.
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	if most > 2*maxStatsFetches {
		t.Errorf("%d requests at once", most)
	}
	if most < 2 {
		t.Errorf("requests never overlapped (%d)", most)
	}
}
