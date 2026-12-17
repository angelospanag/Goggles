package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/linux"
	"github.com/angelospanag/goggles/internal/manifest"
	"github.com/angelospanag/goggles/internal/settings"
	"github.com/egoist/mygo/ui"
)

// finishedToKeep is how many finished downloads the Downloads screen remembers.
const finishedToKeep = 20

// The texts a job shows in more than one place.
const (
	waitingText   = "Waiting to download"
	pausedText    = "Paused — resume to continue"
	cancelledText = "Cancelled — installing again picks up where it stopped"
)

// jobState is where a job is in its life.
type jobState int

const (
	queued jobState = iota
	downloading
	paused
	completed
	failed
	cancelled
)

// job is one install or update. Its signals are the main thread's; its goroutine posts changes.
type job struct {
	install.Queued

	state    *ui.Signal[jobState]
	progress *ui.Signal[float64]
	text     *ui.Signal[string]
	speed    *ui.Signal[string]
	err      *ui.Signal[string]

	// build is nil for a download restored after a restart, until it runs and resolves again.
	build   *manifest.Build
	cancel  context.CancelFunc
	pausing bool
}

func newJob(q install.Queued, b *manifest.Build) *job {
	return &job{
		Queued:   q,
		build:    b,
		state:    ui.NewSignal(queued),
		progress: ui.NewSignal(0.0),
		text:     ui.NewSignal(waitingText),
		speed:    ui.NewSignal(""),
		err:      ui.NewSignal(""),
	}
}

// update reports whether the job is an update rather than an install: it has files to remove.
func (j *job) update() bool { return len(j.RemoveAfter) > 0 }

func (j *job) set(state jobState, text string) {
	j.state.Set(state)
	j.text.Set(text)
	if state != downloading {
		j.speed.Set("")
	}
}

func (j *job) finish(state jobState, text string, err error) {
	if err != nil {
		j.err.Set(err.Error())
	}
	if state == completed {
		j.progress.Set(1)
	}
	j.set(state, text)
}

// queued returns the job as the queue file keeps it.
func (j *job) queued() install.Queued {
	q := j.Queued
	q.Paused = j.state.Peek() == paused
	return q
}

// downloader fetches builds: *download.Engine, and *linux.Installers for Linux versions.
type downloader interface {
	Download(
		ctx context.Context, b manifest.Build, dir, supportDir string, progress func(download.Progress),
	) (download.Report, error)
}

// jobs is the download queue. It lives as long as the signed-in session.
//
// One job runs at a time, since the engine already fills the connection. Pausing cancels the
// download and keeps the job; the engine resumes by re-hashing. The queue is kept in a file and
// comes back paused, so the app never starts a download unasked.
//
// Everything runs on the main thread except the downloads, which post back.
type jobs struct {
	post       func(func())
	engine     downloader
	installers downloader
	unfinished *install.Unfinished
	store      install.Queue
	supportDir func(productID int64) string
	// resolve resolves a restored download's build again.
	resolve func(ctx context.Context, q install.Queued) (manifest.Build, error)
	// failed shows a download that failed on the error screen.
	failed func(title string, err error)
	// ended is told when a job leaves the queue, so the library can look at the disk again.
	ended func(*job)
	units func() settings.Units

	// queue is the waiting, downloading and paused, in running order; finished the rest, newest
	// first.
	queue    *ui.Signal[[]*job]
	finished *ui.Signal[[]*job]
	running  *job
}

func newJobs() *jobs {
	return &jobs{
		queue:    ui.NewSignalFunc[[]*job](nil, nil),
		finished: ui.NewSignalFunc[[]*job](nil, nil),
	}
}

// find returns productID's job in the queue, or nil. Read in a binding, it follows the queue.
func (q *jobs) find(productID int64) *job {
	for _, j := range q.queue.Get() {
		if j.ProductID == productID {
			return j
		}
	}
	return nil
}

// restore puts the downloads left from the last run back in the queue, paused.
func (q *jobs) restore() {
	queue := q.queue.Peek()
	for _, entry := range q.store.Load() {
		if ui.Untrack(func() *job { return q.find(entry.ProductID) }) != nil {
			continue
		}
		j := newJob(entry, nil)
		j.set(paused, pausedText)
		queue = append(queue, j)
	}
	q.queue.Set(queue)
}

// start queues b at path, or resumes the job already queued for the product. removeAfter are files
// an update drops: deleted once it completes, so a failed one leaves the old build runnable.
func (q *jobs) start(
	productID int64,
	title string,
	b manifest.Build,
	path string,
	removeAfter []string,
) *job {
	if j := ui.Untrack(func() *job { return q.find(productID) }); j != nil {
		q.resume(j)
		return j
	}
	j := newJob(install.Queued{
		ProductID:   productID,
		Title:       title,
		OS:          b.Platform,
		BuildID:     b.ID,
		Path:        path,
		RemoveAfter: removeAfter,
	}, &b)
	q.queue.Set(append(q.queue.Peek(), j))
	q.persist()
	q.pump()
	return j
}

func (q *jobs) pause(j *job) {
	switch j.state.Peek() {
	case downloading:
		j.pausing = true
		j.cancel()
	case queued:
		j.set(paused, "Paused")
		q.persist()
	default:
	}
}

func (q *jobs) resume(j *job) {
	if j.state.Peek() != paused {
		return
	}
	j.set(queued, waitingText)
	q.persist()
	q.pump()
}

func (q *jobs) resumeAll() {
	for _, j := range q.queue.Peek() {
		if j.state.Peek() == paused {
			j.set(queued, waitingText)
		}
	}
	q.persist()
	q.pump()
}

// cancelJob stops and forgets a download. Its files stay; installing again picks up from them.
func (q *jobs) cancelJob(j *job) {
	if j.state.Peek() == downloading {
		j.cancel()
		return
	}
	queue := q.queue.Peek()
	i := slices.Index(queue, j)
	if i < 0 {
		return
	}
	q.queue.Set(slices.Delete(slices.Clone(queue), i, i+1))
	j.finish(cancelled, cancelledText, nil)
	q.archive(j)
	q.persist()
}

// moveTo moves a waiting download to index i of the queue, never ahead of the one downloading.
func (q *jobs) moveTo(j *job, i int) {
	queue := q.queue.Peek()
	from := slices.Index(queue, j)
	if from < 0 || j == q.running {
		return
	}
	first := 0
	if q.running != nil && slices.Contains(queue, q.running) {
		first = 1
	}
	i = min(max(i, first), len(queue)-1)
	if i == from {
		return
	}
	queue = slices.Delete(slices.Clone(queue), from, from+1)
	q.queue.Set(slices.Insert(queue, i, j))
	q.persist()
}

// reorder moves the jobs at rows to before index to. The one downloading stays first.
func (q *jobs) reorder(rows []int, to int) {
	queue := ui.MoveItems(slices.Clone(q.queue.Peek()), rows, to)
	if i := slices.Index(queue, q.running); i > 0 {
		queue = slices.Insert(slices.Delete(queue, i, i+1), 0, q.running)
	}
	q.queue.Set(queue)
	q.persist()
}

func (q *jobs) clearFinished() { q.finished.Set(nil) }

// cancelAll stops everything and forgets the queue, for signing out.
func (q *jobs) cancelAll() {
	var keep []*job
	for _, j := range q.queue.Peek() {
		if j == q.running {
			j.cancel()
			keep = append(keep, j)
		}
	}
	q.queue.Set(keep)
	if err := q.store.Save(nil); err != nil {
		q.failed("The download queue", err)
	}
}

// pump starts the next waiting download, unless one is running.
func (q *jobs) pump() {
	queue := q.queue.Peek()
	i := slices.IndexFunc(queue, func(j *job) bool { return j.state.Peek() == queued })
	if q.running != nil || i < 0 {
		return
	}
	j := queue[i]
	// The one downloading goes first, where the Downloads screen shows it large.
	queue = slices.Insert(slices.Delete(slices.Clone(queue), i, i+1), 0, j)
	q.queue.Set(queue)
	q.running = j

	ctx, cancel := context.WithCancel(context.Background())
	j.cancel, j.pausing = cancel, false
	j.set(downloading, "Preparing…")
	m := meter{bar: j.progress.Peek()}
	go func() {
		report, removed, err := q.download(ctx, j, j.Queued, j.build, &m)
		q.post(func() { q.done(j, report, removed, err) })
	}()
}

// download runs one job, off the main thread: everything it touches it was handed.
func (q *jobs) download(
	ctx context.Context, j *job, entry install.Queued, b *manifest.Build, m *meter,
) (download.Report, int, error) {
	if b == nil {
		resolved, err := q.resolve(ctx, entry)
		if err != nil {
			return download.Report{}, 0, err
		}
		b = &resolved
		q.post(func() { j.build = b })
	}
	show := func(p download.Progress) {
		if r, ok := m.sample(p, time.Now()); ok {
			q.post(func() { j.show(r, q.units()) })
		}
	}
	if b.Platform == linux.Platform {
		// It marks an install only once complete, and removes what an update drops.
		report, err := q.installers.Download(ctx, *b, entry.Path, "", show)
		return report, 0, err
	}
	// Until it completes, the folder can hold GOG's marker without the game: not installed.
	if err := q.unfinished.Mark(entry.ProductID, entry.Path); err != nil {
		return download.Report{}, 0, fmt.Errorf("recording the install: %w", err)
	}
	report, err := q.engine.Download(
		ctx,
		*b,
		entry.Path,
		q.supportDir(entry.ProductID),
		show,
	)
	if err != nil {
		return report, 0, err
	}
	removed, err := install.RemoveFiles(entry.Path, entry.RemoveAfter)
	if err != nil {
		return report, removed, fmt.Errorf("removing what the new build dropped: %w", err)
	}
	if err := q.unfinished.Clear(entry.ProductID); err != nil {
		return report, removed, fmt.Errorf("recording the install: %w", err)
	}
	return report, removed, nil
}

// done settles a job its goroutine has finished with.
func (q *jobs) done(j *job, report download.Report, removed int, err error) {
	j.cancel()
	q.running = nil
	switch {
	case err == nil && report.Downloaded == 0 && removed == 0:
		j.finish(completed, "Already up to date", nil)
	case err == nil:
		j.finish(completed, fmt.Sprintf("Installed %s in %s",
			q.units().Size(report.BytesWritten), downloadTime(report.Duration)), nil)
	case errors.Is(err, context.Canceled) && j.pausing:
		j.set(paused, pausedText)
	case errors.Is(err, context.Canceled):
		j.finish(cancelled, cancelledText, nil)
	default:
		j.finish(failed, "", err)
		q.failed(j.Title+" could not be installed", err)
	}
	if j.state.Peek() != paused {
		queue := q.queue.Peek()
		if i := slices.Index(queue, j); i >= 0 {
			q.queue.Set(slices.Delete(slices.Clone(queue), i, i+1))
			q.archive(j)
		}
	}
	q.persist()
	q.pump()
}

func (q *jobs) archive(j *job) {
	finished := slices.Insert(slices.Clone(q.finished.Peek()), 0, j)
	q.finished.Set(finished[:min(len(finished), finishedToKeep)])
	if q.ended != nil {
		q.ended(j)
	}
}

func (q *jobs) persist() {
	queue := q.queue.Peek()
	entries := make([]install.Queued, len(queue))
	for i, j := range queue {
		entries[i] = j.queued()
	}
	if err := q.store.Save(entries); err != nil {
		q.failed("The download queue could not be saved", err)
	}
}

// reading is what a meter makes of the engine's progress, for the main thread to show.
type reading struct {
	bar, fraction  float64
	bytes, total   int64
	bytesPerSecond float64
	secondsLeft    float64
	checking       bool
	unpacking      bool
}

// meter turns the engine's progress into what a job shows, throttled, as a large build reports
// thousands of chunks. It belongs to the goroutine running the download.
type meter struct {
	// bar never moves back: a resume re-hashes from the top, and the bar holds where it was.
	bar            float64
	last           time.Time
	networkBytes   int64
	bytesPerSecond float64
}

const (
	// progressInterval is how often the bar may move.
	progressInterval = 100 * time.Millisecond
	// speedSmoothing is how much each new speed sample counts against the running average.
	speedSmoothing = 0.25
)

func (m *meter) sample(p download.Progress, now time.Time) (reading, bool) {
	elapsed := now.Sub(m.last)
	if m.last.IsZero() {
		elapsed = 0
	}
	if p.Chunks != p.TotalChunks && !m.last.IsZero() && elapsed < progressInterval {
		return reading{}, false
	}
	m.last = now
	if p.Unpacking {
		// The bar stays full: the download is done, and this is quick beside it.
		return reading{bar: 1, fraction: p.Fraction(), unpacking: true}, true
	}

	// Only network bytes count towards speed; re-hashed chunks would show an absurd one.
	network := p.Bytes - p.SkippedBytes
	if elapsed > 0 && network >= m.networkBytes {
		sample := float64(network-m.networkBytes) / elapsed.Seconds()
		if m.bytesPerSecond == 0 {
			m.bytesPerSecond = sample
		} else {
			m.bytesPerSecond = speedSmoothing*sample + (1-speedSmoothing)*m.bytesPerSecond
		}
	}
	m.networkBytes = network

	fraction := p.Fraction()
	m.bar = max(m.bar, fraction)
	r := reading{
		bar:            m.bar,
		fraction:       fraction,
		bytes:          p.Bytes,
		total:          p.TotalBytes,
		bytesPerSecond: m.bytesPerSecond,
		checking:       fraction+0.001 < m.bar,
	}
	if m.bytesPerSecond > 0 {
		r.secondsLeft = float64(p.TotalBytes-p.Bytes) / m.bytesPerSecond
	}
	return r, true
}

// show puts a reading on the job.
func (j *job) show(r reading, units settings.Units) {
	j.progress.Set(r.bar)
	percent := int(math.Round(r.fraction * 100))
	switch {
	case r.unpacking:
		j.text.Set(fmt.Sprintf("Unpacking · %d%%", percent))
	case r.checking:
		j.text.Set(fmt.Sprintf("Checking what is already downloaded · %d%%", percent))
	default:
		j.text.Set(
			fmt.Sprintf("%d%% · %s of %s", percent, units.Size(r.bytes), units.Size(r.total)),
		)
	}
	if r.bytesPerSecond < 1 {
		j.speed.Set("")
		return
	}
	j.speed.Set(units.Rate(r.bytesPerSecond) + timeLeft(r.secondsLeft))
}
