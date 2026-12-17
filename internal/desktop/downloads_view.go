package desktop

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	downloadsPage = s.Of(
		s.Width(s.Fill),
		s.MaxWidth(900),
		s.Padding(28, 32, 24, 32),
		s.Gap(14),
		s.Grow(1),
		s.MinHeight(0),
	)
	jobRow = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(14),
		s.Padding(12),
		s.Radius(10),
		s.Background(
			s.Palette.Surface,
		),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Margin(0, 0, 8, 0),
	)
	jobCover = s.Of(
		s.Width(48),
		s.Height(68),
		s.Radius(6),
		s.Overflow(s.Clip),
		s.Background(raised),
		s.NoShrink(true),
	)
	jobBody  = s.Of(s.Grow(1), s.MinWidth(0), s.Gap(5))
	handle   = s.Of(s.FontSize(18), muted, s.Cursor(s.CursorGrab), s.Width(18))
	iconBtn  = s.Of(s.MinWidth(34), s.Padding(4, 8))
	doneMark = s.Of(
		s.Width(26),
		s.Height(26),
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.TextColor(s.Hex("#FFFFFF")),
		s.FontWeight(s.Bold),
		s.NoShrink(true),
	)
	updateTag = s.Of(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(amber))
)

// summary says what the queue holds: "1 downloading · 2 waiting · 1 paused".
func (q *jobs) summary() string {
	var downloadingN, waiting, pausedN int
	for _, j := range q.queue.Get() {
		switch j.state.Get() {
		case downloading:
			downloadingN++
		case queued:
			waiting++
		case paused:
			pausedN++
		default:
		}
	}
	var parts []string
	if downloadingN > 0 {
		parts = append(parts, "1 downloading")
	}
	if waiting > 0 {
		parts = append(parts, strconv.Itoa(waiting)+" waiting")
	}
	if pausedN > 0 {
		parts = append(parts, strconv.Itoa(pausedN)+" paused")
	}
	if len(parts) == 0 {
		return "Nothing in the queue"
	}
	return strings.Join(parts, " · ")
}

func (q *jobs) anyPaused() bool {
	return slices.ContainsFunc(q.queue.Get(), func(j *job) bool { return j.state.Get() == paused })
}

// downloadsView is the Downloads screen: the queue in running order, and what finished recently.
func (h *home) downloadsView() {
	q := h.jobs
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.MinHeight(0)).Children(func() {
		ui.Column().Style(downloadsPage).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.Column().Style(s.Grow(1)).Children(func() {
					ui.Text("Downloads").Style(title)
					ui.Text(q.summary).Style(muted)
				})
				ui.Show(q.anyPaused, func() { ui.Button("Resume all").OnClick(q.resumeAll) })
			})
			ui.Show(
				func() bool { return len(q.queue.Get()) == 0 && len(q.finished.Get()) == 0 },
				func() {
					ui.Column().Style(card, s.Margin(20, 0)).Children(func() {
						ui.Text("Nothing to download").Style(s.FontSize(17), s.FontWeight(s.Bold))
						ui.Text("Install or update a game from its page and it joins the queue here. One downloads " +
							"at a time, in the order shown; drag the handle to change it.").
							Style(muted)
					})
				},
			)
			ui.Show(func() bool { return len(q.queue.Get()) > 0 }, func() {
				ui.List(q.queue, func(j *job) *job { return j }, h.queuedRow).
					EstimatedRowHeight(96).
					Reorder(q.reorder).
					Label("Download queue").
					Style(s.Grow(1), s.MinHeight(120))
			})
			ui.Show(func() bool { return len(q.finished.Get()) > 0 }, func() {
				ui.Row().Style(s.Align(s.Center), s.Margin(12, 0, 0, 0)).Children(func() {
					ui.Text("FINISHED").Style(overline, s.Grow(1))
					ui.Button("Clear").OnClick(q.clearFinished)
				})
				ui.ScrollView().Style(s.MaxHeight(280)).Children(func() {
					ui.For(q.finished, func(j *job) *job { return j }, h.finishedRow)
				})
			})
		})
	})
}

// jobCoverOf shows the cover of a job's game, when the library has it.
func (h *home) jobCoverOf(j *job) {
	ui.Box().Style(jobCover).Children(func() {
		if t := h.library.find(j.ProductID); t != nil {
			cover(t)
		}
	})
}

func (h *home) queuedRow(j *job, _ ui.ListRow) {
	q := h.jobs
	running := func() bool { return j.state.Get() == downloading }
	ui.Row().Style(jobRow).Children(func() {
		ui.Show(running, func() { ui.Spinner().Style(s.Width(18)) }, func() {
			ui.Text("⠿").Style(handle).Tooltip("Drag to reorder")
		})
		h.jobCoverOf(j)
		ui.Column().Style(jobBody).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(j.Title).Style(s.FontWeight(s.Semibold), s.SingleLine(true))
				ui.Text(platformName(j.OS)).Style(small)
				if j.update() {
					ui.Text("Update").Style(updateTag)
				}
			})
			ui.ProgressBar(j.progress).Style(s.Height(6))
			ui.Row().Style(s.Gap(12)).Children(func() {
				ui.Text(j.text).Style(small, s.Grow(1))
				ui.Text(j.speed).Style(small, s.FontWeight(s.Semibold))
			})
		})
		ui.Row().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return j.state.Get() == paused }, func() {
				ui.Button("▶").
					Label("Resume").
					Tooltip("Resume").
					Style(iconBtn).
					OnClick(func() { q.resume(j) })
			}, func() {
				ui.Button("❚❚").
					Label("Pause").
					Tooltip("Pause").
					Style(iconBtn).
					OnClick(func() { q.pause(j) })
			})
			ui.Show(func() bool { return !running() }, func() {
				ui.Button("⇡").Label("Download next").Tooltip("Download next").Style(iconBtn).
					OnClick(func() { q.moveTo(j, 0) })
				ui.Button("↑").Label("Move up").Tooltip("Move up").Style(iconBtn).
					OnClick(func() { q.moveTo(j, slices.Index(q.queue.Peek(), j)-1) })
				ui.Button("↓").Label("Move down").Tooltip("Move down").Style(iconBtn).
					OnClick(func() { q.moveTo(j, slices.Index(q.queue.Peek(), j)+1) })
			})
			ui.Button("✕").Label("Cancel").Style(iconBtn).
				Tooltip("Cancel — the files stay, and installing again picks up from them").
				OnClick(func() { q.cancelJob(j) })
			ui.Button("→").
				Label("Open the game's page").
				Tooltip("Open the game's page").
				Style(iconBtn).
				OnClick(func() { h.openGame(j.ProductID) })
		})
	})
}

func (h *home) finishedRow(j *job) {
	ui.Row().Style(jobRow).Children(func() {
		ui.Show(func() bool { return j.state.Get() == completed }, func() {
			ui.Text("✓").Style(doneMark, s.Background(installed))
		}, func() {
			ui.Text("!").Style(doneMark, s.Background(danger))
		})
		ui.Column().Style(jobBody).Children(func() {
			ui.Text(j.Title).Style(s.FontWeight(s.Semibold))
			ui.Show(func() bool { return j.err.Get() != "" }, func() {
				ui.Text(j.err).Style(errorText, s.FontSize(12))
			}, func() {
				ui.Text(j.text).Style(small)
			})
		})
		ui.Button("Open game").OnClick(func() { h.openGame(j.ProductID) })
	})
}
