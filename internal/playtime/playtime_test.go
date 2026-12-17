package playtime

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
)

const productID = 1136126792

var start = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

// fakeGOG fakes the sessions endpoint: it answers with status, or fails while offline.
type fakeGOG struct {
	mu      sync.Mutex
	status  int
	offline bool
	posts   []post
}

type post struct {
	url  string
	body map[string]int64
}

func (f *fakeGOG) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.offline {
		return nil, errors.New("offline")
	}
	var body map[string]int64
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		return nil, err
	}
	f.posts = append(f.posts, post{req.URL.String(), body})
	return &http.Response{StatusCode: f.status, Body: http.NoBody, Request: req}, nil
}

func newFake() *fakeGOG { return &fakeGOG{status: http.StatusCreated} }

func reporter(t *testing.T, f *fakeGOG, dir, userID string) *Reporter {
	t.Helper()
	tokens := auth.NewMemoryStore(&auth.Tokens{AccessToken: "a", RefreshToken: "r", UserID: userID})
	return NewReporter(
		gameplay.New(&http.Client{Transport: f}),
		tokens,
		filepath.Join(dir, "playtime.json"),
	)
}

func TestASessionIsPostedWithItsStartAndWholeMinutes(t *testing.T) {
	f := newFake()
	minutes, err := reporter(
		t,
		f,
		t.TempDir(),
		"48485266454929432",
	).Record(t.Context(), productID, start, start.Add(12*time.Minute+54*time.Second))
	if err != nil || minutes != 12 {
		t.Fatalf("minutes %d, %v", minutes, err)
	}
	if len(f.posts) != 1 {
		t.Fatalf("posts %v", f.posts)
	}
	p := f.posts[0]
	if p.url != "https://gameplay.gog.com/games/1136126792/users/48485266454929432/sessions" ||
		p.body["session_date"] != start.Unix() || p.body["time"] != 12 {
		t.Errorf("post %+v", p)
	}
}

func TestASessionUnderAMinuteIsNotReported(t *testing.T) {
	f := newFake()
	if minutes, err := reporter(
		t,
		f,
		t.TempDir(),
		"1",
	).Record(t.Context(), productID, start, start.Add(59*time.Second)); minutes != 0 || err != nil ||
		len(f.posts) != 0 {
		t.Errorf("minutes %d, %v, posts %v", minutes, err, f.posts)
	}
}

func TestASessionPlayedOfflineGoesOutWithTheNextFlush(t *testing.T) {
	f := newFake()
	r := reporter(t, f, t.TempDir(), "1")
	f.offline = true
	if _, err := r.Record(t.Context(), productID, start, start.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.offline = false
	if n, err := r.Flush(t.Context()); n != 1 || err != nil || f.posts[0].body["time"] != 30 {
		t.Errorf("sent %d, %v, posts %v", n, err, f.posts)
	}
	if n, _ := r.Flush(t.Context()); n != 0 {
		t.Errorf("sent %d twice", n)
	}
}

func TestRefusedAndFailedSessions(t *testing.T) {
	tests := []struct {
		status int
		kept   bool
	}{
		// GOG will never take it, so it is not retried forever.
		{http.StatusBadRequest, false},
		{http.StatusServiceUnavailable, true},
		{http.StatusTooManyRequests, true},
	}
	for _, tt := range tests {
		f := newFake()
		r := reporter(t, f, t.TempDir(), "1")
		f.status = tt.status
		if _, err := r.Record(t.Context(), productID, start, start.Add(5*time.Minute)); err != nil {
			t.Fatal(err)
		}
		f.status = http.StatusCreated
		if n, _ := r.Flush(t.Context()); (n == 1) != tt.kept {
			t.Errorf("%d: %d sent later", tt.status, n)
		}
	}
}

func TestAnotherAccountNeverReceivesTheLastOnesSessions(t *testing.T) {
	f, dir := newFake(), t.TempDir()
	f.offline = true
	if _, err := reporter(
		t,
		f,
		dir,
		"1",
	).Record(t.Context(), productID, start, start.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.offline = false
	if n, _ := reporter(t, f, dir, "2").Flush(t.Context()); n != 0 || len(f.posts) != 0 {
		t.Errorf("sent %d for the wrong account", n)
	}
	if n, _ := reporter(t, f, dir, "1").Flush(t.Context()); n != 1 {
		t.Errorf("sent %d", n)
	}
}
