// Package playtime reports how long games were played to GOG, which keeps play time but never
// measures it.
//
// Reporter queues each session on disk before sending it, so one played offline goes out later.
package playtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/atomicfile"
	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
)

// Reporter reports play sessions. Each is queued with the user who played it, so another account
// never receives it, and removed once GOG takes it.
type Reporter struct {
	gameplay *gameplay.Client
	tokens   auth.Store
	path     string

	mu sync.Mutex
}

type session struct {
	UserID    int64 `json:"userId"`
	ProductID int64 `json:"productId"`
	StartedAt int64 `json:"startedAt"`
	Minutes   int   `json:"minutes"`
}

// NewReporter returns a reporter that keeps its queue at path.
func NewReporter(c *gameplay.Client, tokens auth.Store, path string) *Reporter {
	return &Reporter{gameplay: c, tokens: tokens, path: path}
}

// Record queues a session and sends everything queued. It returns the minutes recorded: 0 for a
// session under a minute, or when nobody is signed in.
func (r *Reporter) Record(
	ctx context.Context,
	productID int64,
	started, ended time.Time,
) (int, error) {
	minutes := int(ended.Sub(started) / time.Minute)
	user, ok := r.user()
	if minutes < 1 || !ok {
		return 0, nil
	}
	r.mu.Lock()
	queue := r.load()
	queue = append(
		queue,
		session{UserID: user, ProductID: productID, StartedAt: started.Unix(), Minutes: minutes},
	)
	err := r.save(queue)
	r.mu.Unlock()
	if err != nil {
		return 0, err
	}
	if _, err := r.Flush(ctx); err != nil {
		return minutes, err
	}
	return minutes, nil
}

// Flush sends the user's queued sessions and returns how many GOG took. One refused for good is
// dropped; on any other failure the rest wait.
func (r *Reporter) Flush(ctx context.Context) (int, error) {
	user, ok := r.user()
	if !ok {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	queue := r.load()
	sent := 0
	for i := 0; i < len(queue); {
		s := queue[i]
		if s.UserID != user {
			i++
			continue
		}
		err := r.gameplay.PostSession(ctx, s.ProductID, user, time.Unix(s.StartedAt, 0), s.Minutes)
		if err != nil && !refused(err) {
			break
		}
		if err == nil {
			sent++
		}
		queue = append(queue[:i], queue[i+1:]...)
		if err := r.save(queue); err != nil {
			return sent, err
		}
	}
	return sent, nil
}

// refused reports a 4xx other than an expired sign-in, a timeout or rate limiting.
func refused(err error) bool {
	var status *gog.StatusError
	if !errors.As(err, &status) {
		return false
	}
	switch status.StatusCode {
	case http.StatusUnauthorized, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return status.StatusCode >= 400 && status.StatusCode < 500
}

// user returns the signed-in user from the stored tokens, so recording works offline.
func (r *Reporter) user() (int64, bool) {
	t, err := r.tokens.Load()
	if err != nil {
		return 0, false
	}
	id, err := strconv.ParseInt(t.UserID, 10, 64)
	return id, err == nil
}

func (r *Reporter) load() []session {
	data, err := os.ReadFile(r.path)
	if err != nil {
		return nil
	}
	var queue []session
	if err := json.Unmarshal(data, &queue); err != nil {
		return nil
	}
	return queue
}

func (r *Reporter) save(queue []session) error {
	data, err := json.MarshalIndent(queue, "", "  ")
	if err != nil {
		return fmt.Errorf("playtime: %w", err)
	}
	return atomicfile.Write(r.path, data)
}
