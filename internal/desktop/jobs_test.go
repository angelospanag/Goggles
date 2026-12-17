package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/manifest"
	"github.com/angelospanag/goggles/internal/settings"
)

// fetch is one call to the fake downloader, held until the test answers it.
type fetch struct {
	ctx      context.Context
	build    manifest.Build
	progress func(download.Progress)
	answer   chan fetchResult
}

type fetchResult struct {
	report download.Report
	err    error
}

// fakeEngine hands each download to the test, which finishes it when it likes.
type fakeEngine struct{ calls chan fetch }

func (f fakeEngine) Download(
	ctx context.Context, b manifest.Build, _, _ string, progress func(download.Progress),
) (download.Report, error) {
	answer := make(chan fetchResult)
	f.calls <- fetch{ctx, b, progress, answer}
	select {
	case r := <-answer:
		return r.report, r.err
	case <-ctx.Done():
		return download.Report{}, ctx.Err()
	}
}

// queueTest is a download queue whose main thread is the test: posts wait until it runs them.
type queueTest struct {
	t       *testing.T
	q       *jobs
	engine  fakeEngine
	posts   chan func()
	failure []string
	ended   []int64
}

func newQueueTest(t *testing.T) *queueTest {
	t.Helper()
	dir := t.TempDir()
	qt := &queueTest{t: t, engine: fakeEngine{make(chan fetch)}, posts: make(chan func(), 64)}
	q := newJobs()
	q.post = func(f func()) { qt.posts <- f }
	q.engine = qt.engine
	q.unfinished = install.NewUnfinished(filepath.Join(dir, "unfinished-installs.json"))
	q.store = install.Queue{Path: filepath.Join(dir, "downloads.json")}
	q.supportDir = func(id int64) string { return filepath.Join(dir, "support", strconv.FormatInt(id, 10)) }
	q.resolve = func(context.Context, install.Queued) (manifest.Build, error) {
		return manifest.Build{ID: "resolved"}, nil
	}
	q.failed = func(title string, _ error) { qt.failure = append(qt.failure, title) }
	q.ended = func(j *job) { qt.ended = append(qt.ended, j.ProductID) }
	q.units = func() settings.Units { return settings.Binary }
	qt.q = q
	return qt
}

// next waits for the engine to be asked for a download.
func (qt *queueTest) next() fetch {
	qt.t.Helper()
	for {
		select {
		case f := <-qt.engine.calls:
			return f
		case post := <-qt.posts:
			post()
		case <-time.After(5 * time.Second):
			qt.t.Fatal("no download started")
		}
	}
}

// settle runs posts until the queue has nothing running and nothing more is posted.
func (qt *queueTest) settle() {
	qt.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case post := <-qt.posts:
			post()
		case <-time.After(20 * time.Millisecond):
			if qt.q.running == nil {
				return
			}
		case <-deadline:
			qt.t.Fatal("the queue did not settle")
		}
	}
}

func (qt *queueTest) start(id int64, title string) *job {
	qt.t.Helper()
	return qt.q.start(id, title, manifest.Build{ID: title + "-build", Platform: "osx"},
		filepath.Join(qt.t.TempDir(), title), nil)
}

func ids(js []*job) []int64 {
	out := make([]int64, len(js))
	for i, j := range js {
		out[i] = j.ProductID
	}
	return out
}

func TestJobsRunOneAtATimeInOrder(t *testing.T) {
	qt := newQueueTest(t)
	a := qt.start(1, "a")
	b := qt.start(2, "b")

	first := qt.next()
	if first.build.ID != "a-build" {
		t.Fatalf("first download is %q", first.build.ID)
	}
	if a.state.Peek() != downloading || b.state.Peek() != queued {
		t.Fatalf("states %v, %v", a.state.Peek(), b.state.Peek())
	}
	first.answer <- fetchResult{report: download.Report{Downloaded: 3, BytesWritten: 2048, Duration: 1500 * time.Millisecond}}

	second := qt.next()
	if second.build.ID != "b-build" {
		t.Fatalf("second download is %q", second.build.ID)
	}
	if got := a.text.Peek(); got != "Installed 2.0 KiB in 1.5 s" {
		t.Errorf("finished text %q", got)
	}
	second.answer <- fetchResult{}
	qt.settle()

	if got := b.text.Peek(); got != "Already up to date" {
		t.Errorf("text for nothing downloaded %q", got)
	}
	if len(qt.q.queue.Peek()) != 0 {
		t.Errorf("queue still holds %v", ids(qt.q.queue.Peek()))
	}
	if got := ids(qt.q.finished.Peek()); !slices.Equal(got, []int64{2, 1}) {
		t.Errorf("finished %v, want newest first", got)
	}
	if !slices.Equal(qt.ended, []int64{1, 2}) {
		t.Errorf("ended %v", qt.ended)
	}
	if qt.q.unfinished.Has(1, a.Path) {
		t.Error("a completed install is still recorded as unfinished")
	}
	if len(qt.q.store.Load()) != 0 {
		t.Error("the queue file still holds finished downloads")
	}
}

func TestPausingKeepsTheJobAndResumeStartsItAgain(t *testing.T) {
	qt := newQueueTest(t)
	j := qt.start(1, "a")
	qt.next()

	qt.q.pause(j)
	qt.settle()
	if j.state.Peek() != paused || j.text.Peek() != pausedText {
		t.Fatalf("after pause: %v %q", j.state.Peek(), j.text.Peek())
	}
	if !qt.q.unfinished.Has(1, j.Path) {
		t.Error("a paused install is not recorded as unfinished")
	}
	if saved := qt.q.store.Load(); len(saved) != 1 || !saved[0].Paused {
		t.Errorf("queue file %+v, want one paused entry", saved)
	}

	// Installing again resumes the job rather than queueing a second one.
	if again := qt.start(1, "a"); again != j {
		t.Error("starting a queued game made a second job")
	}
	f := qt.next()
	f.answer <- fetchResult{}
	qt.settle()
	if j.state.Peek() != completed {
		t.Errorf("state %v", j.state.Peek())
	}
}

func TestCancelAndFailureLeaveTheQueue(t *testing.T) {
	qt := newQueueTest(t)
	a := qt.start(1, "a")
	b := qt.start(2, "b")
	qt.next()

	qt.q.cancelJob(b) // waiting: goes at once
	if b.state.Peek() != cancelled || slices.Contains(qt.q.queue.Peek(), b) {
		t.Fatalf("waiting job not cancelled: %v", b.state.Peek())
	}
	qt.q.cancelJob(a) // downloading: goes when the engine stops
	qt.settle()
	if a.state.Peek() != cancelled || a.text.Peek() != cancelledText {
		t.Errorf("running job: %v %q", a.state.Peek(), a.text.Peek())
	}

	c := qt.start(3, "c")
	f := qt.next()
	f.answer <- fetchResult{err: errors.New("disk full")}
	qt.settle()
	if c.state.Peek() != failed || c.err.Peek() != "disk full" {
		t.Errorf("failed job: %v %q", c.state.Peek(), c.err.Peek())
	}
	if !slices.Equal(qt.failure, []string{"c could not be installed"}) {
		t.Errorf("reported %v", qt.failure)
	}
}

func TestRestoredJobsArePausedAndResolveWhenResumed(t *testing.T) {
	qt := newQueueTest(t)
	if err := qt.q.store.Save([]install.Queued{
		{ProductID: 7, Title: "seven", Path: t.TempDir()},
		{ProductID: 8, Title: "eight", Path: t.TempDir(), Paused: true},
	}); err != nil {
		t.Fatal(err)
	}
	qt.q.restore()
	queue := qt.q.queue.Peek()
	if !slices.Equal(ids(queue), []int64{7, 8}) {
		t.Fatalf("restored %v", ids(queue))
	}
	for _, j := range queue {
		if j.state.Peek() != paused || j.build != nil {
			t.Errorf("restored %d: %v, build %v", j.ProductID, j.state.Peek(), j.build)
		}
	}

	qt.q.resumeAll()
	f := qt.next()
	if f.build.ID != "resolved" {
		t.Errorf("restored job downloaded %q, want the build resolved again", f.build.ID)
	}
	f.answer <- fetchResult{}
	qt.next().answer <- fetchResult{}
	qt.settle()
	if len(qt.q.queue.Peek()) != 0 {
		t.Errorf("queue %v", ids(qt.q.queue.Peek()))
	}
}

func TestReorderingNeverMovesAheadOfTheRunningJob(t *testing.T) {
	qt := newQueueTest(t)
	a := qt.start(1, "a")
	b := qt.start(2, "b")
	c := qt.start(3, "c")
	qt.next()

	qt.q.moveTo(c, 0)
	if got := ids(qt.q.queue.Peek()); !slices.Equal(got, []int64{1, 3, 2}) {
		t.Errorf("after moveTo(c, 0): %v", got)
	}
	qt.q.moveTo(a, 2) // the running job stays put
	qt.q.reorder([]int{0}, 3)
	if got := ids(qt.q.queue.Peek()); !slices.Equal(got, []int64{1, 3, 2}) {
		t.Errorf("the running job moved: %v", got)
	}
	qt.q.reorder([]int{2}, 1)
	if got := ids(qt.q.queue.Peek()); !slices.Equal(got, []int64{1, 2, 3}) {
		t.Errorf("after reorder: %v", got)
	}
	if saved := qt.q.store.Load(); len(saved) != 3 || saved[1].ProductID != b.ProductID {
		t.Errorf("queue file %+v", saved)
	}
	qt.q.cancelAll()
	qt.settle()
}

func TestAnUpdateRemovesDroppedFilesOnlyOnceComplete(t *testing.T) {
	qt := newQueueTest(t)
	dir := t.TempDir()
	old := filepath.Join(dir, "winmm.dll")
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	j := qt.q.start(1, "a", manifest.Build{ID: "new"}, dir, []string{"winmm.dll"})
	f := qt.next()
	if _, err := os.Stat(old); err != nil {
		t.Fatal("a dropped file went before the download finished")
	}
	f.answer <- fetchResult{}
	qt.settle()
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dropped file still there: %v", err)
	}
	if j.state.Peek() != completed {
		t.Errorf("state %v", j.state.Peek())
	}
}

func TestMeter(t *testing.T) {
	var m meter
	at := time.Unix(1000, 0)
	p := download.Progress{Bytes: 0, TotalBytes: 1000, TotalChunks: 10}
	if _, ok := m.sample(p, at); !ok {
		t.Fatal("the first sample is shown")
	}
	p.Bytes, p.Chunks = 100, 1
	if _, ok := m.sample(p, at.Add(50*time.Millisecond)); ok {
		t.Error("a sample 50 ms after the last is shown")
	}
	r, ok := m.sample(p, at.Add(time.Second))
	if !ok || r.bytesPerSecond != 100 || r.secondsLeft != 9 {
		t.Errorf("after a second: %+v", r)
	}

	// A resume re-hashes from the top: the bar holds, and skipped bytes are not speed.
	m = meter{bar: 0.5, last: at}
	r, _ = m.sample(
		download.Progress{Bytes: 200, SkippedBytes: 200, TotalBytes: 1000, TotalChunks: 10},
		at.Add(time.Second),
	)
	if r.bar != 0.5 || !r.checking || r.bytesPerSecond != 0 {
		t.Errorf("re-hashing: %+v", r)
	}

	// The last chunk is always shown, however soon.
	r, ok = m.sample(download.Progress{Bytes: 1000, TotalBytes: 1000, Chunks: 10, TotalChunks: 10},
		at.Add(time.Second+time.Millisecond))
	if !ok || r.bar != 1 {
		t.Errorf("last chunk: %+v, %v", r, ok)
	}
}

func TestJobShow(t *testing.T) {
	j := newJob(install.Queued{}, nil)
	j.show(reading{
		bar: 0.25, fraction: 0.25, bytes: 256 << 20, total: 1 << 30, bytesPerSecond: 8 << 20,
		secondsLeft: 96,
	}, settings.Binary)
	if got := j.text.Peek(); got != "25% · 256 MiB of 1.0 GiB" {
		t.Errorf("text %q", got)
	}
	if got := j.speed.Peek(); got == "" {
		t.Error("no speed shown")
	}
	j.show(reading{bar: 0.5, fraction: 0.1, checking: true}, settings.Binary)
	if got := j.text.Peek(); got != "Checking what is already downloaded · 10%" ||
		j.speed.Peek() != "" {
		t.Errorf("checking: %q, speed %q", got, j.speed.Peek())
	}
}
