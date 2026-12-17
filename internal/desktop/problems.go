package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// maxLogBytes is the most of a log Copy log takes: the end of it, where the failure is.
const maxLogBytes = 1_000_000

// problem is a failure shown in full, such as an install that failed. Expected ones, such as being
// offline, stay inline.
type problem struct {
	title, message string
	// details are what a bug report needs beyond the message, if anything.
	details string
	// log is the log that explains it, if there is one: the game's own, the setup log.
	log string
	at  time.Time
}

// text writes the problem as errors.log keeps it and Copy details copies it.
func (p *problem) text(version string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s\n%s\n", p.at.Format("2006-01-02 15:04:05 -07:00"), p.title, p.message)
	if p.details != "" {
		fmt.Fprintln(&b, p.details)
	}
	fmt.Fprintf(&b, "Goggles %s on %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
	return b.String()
}

// problems is the error screen: the problem showing, if any.
type problems struct {
	logs    string // the logs folder, which holds errors.log
	version string
	now     func() time.Time
	open    func(path string) error

	current  *ui.Signal[*problem]
	feedback *ui.Signal[string]
}

func newProblems(logs, version string, open func(string) error) *problems {
	return &problems{
		logs:     logs,
		version:  version,
		now:      time.Now,
		open:     open,
		current:  ui.NewSignal[*problem](nil),
		feedback: ui.NewSignal(""),
	}
}

// report shows a problem and appends it to errors.log. log names the log that explains it, or "".
// Call it on the main thread.
func (ps *problems) report(title, message, details, log string) {
	p := &problem{title: title, message: message, details: details, log: log, at: ps.now()}
	// Best effort: the screen shows the problem whether or not the log can be written.
	if err := os.MkdirAll(ps.logs, 0o700); err == nil {
		if f, err := os.OpenFile(
			ps.errorLog(),
			os.O_APPEND|os.O_CREATE|os.O_WRONLY,
			0o600,
		); err == nil {
			_, _ = f.WriteString(p.text(ps.version) + "\n")
			_ = f.Close()
		}
	}
	ps.feedback.Set("")
	ps.current.Set(p)
}

// reportError reports err as the problem title names.
func (ps *problems) reportError(title string, err error, log string) {
	ps.report(title, err.Error(), causes(err), log)
}

// causes lists the typed errors err wraps, one a line, outermost first; "" when there are none.
func causes(err error) string {
	var lines []string
	var walk func(error)
	walk = func(err error) {
		if err == nil {
			return
		}
		// The standard library's own wrappers add only text, which the message has already.
		if kind := fmt.Sprintf("%T", err); !strings.HasPrefix(kind, "*fmt.") &&
			!strings.HasPrefix(kind, "*errors.") {
			lines = append(lines, kind+": "+err.Error())
		}
		switch e := err.(type) { // this walks the chain itself
		case interface{ Unwrap() error }:
			walk(e.Unwrap())
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				walk(inner)
			}
		}
	}
	walk(err)
	return strings.Join(lines, "\n")
}

func (ps *problems) errorLog() string { return filepath.Join(ps.logs, "errors.log") }

func (ps *problems) dismiss() { ps.current.Set(nil) }

var (
	problemScreen = s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.Background(s.Palette.Background), s.Align(s.Center), s.Justify(s.Center), s.Padding(40))
	problemCard = s.Of(card, s.MaxWidth(640), s.Width(s.Fill))
	problemMark = s.Of(
		s.Width(44),
		s.Height(44),
		s.Radius(999),
		s.Background(danger),
		s.Align(s.Center),
		s.Justify(s.Center),
	)
	detailsText = s.Of(s.Font("Menlo, Consolas, monospace"), s.FontSize(12), s.MaxHeight(220),
		s.Overflow(s.Scroll), s.Background(raised), s.Padding(10), s.Radius(6))
)

// view draws the error screen over everything while there is a problem to show.
func (ps *problems) view() {
	c := ui.Current()
	ui.Show(func() bool { return ps.current.Get() != nil }, func() {
		ui.Column().Style(problemScreen).Children(func() {
			ui.Column().Style(problemCard).Children(func() {
				ui.DynamicOn(ps.current.Get, func(p *problem) {
					if p == nil {
						return
					}
					ps.show(c, p)
				})
			})
		})
	})
}

func (ps *problems) show(c *ui.Context, p *problem) {
	ui.Row().Style(s.Gap(14), s.Align(s.Center)).Children(func() {
		ui.Box().Style(problemMark).Children(func() {
			ui.Text("!").Style(s.FontSize(22), s.FontWeight(s.Bold), s.TextColor(s.Hex("#FFFFFF")))
		})
		ui.Text(p.title).Style(s.FontSize(20), s.FontWeight(s.Bold), s.Grow(1))
	})
	ui.Text(p.message)
	if p.details != "" {
		ui.Collapsible("Technical details", ui.NewSignal(false), func() {
			ui.Text(p.details).Style(detailsText)
		})
	}
	ui.Text("Copy the details or the log into a bug report; everything shown here is also in errors.log.").
		Style(small)
	ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
		ui.Button("Copy details").OnClick(func() {
			c.WriteClipboard(p.text(ps.version))
			ps.feedback.Set("Details copied")
		})
		if p.log != "" {
			ui.Button("Copy log").OnClick(func() {
				log, err := readTail(p.log, maxLogBytes)
				if err != nil {
					ps.feedback.Set("Could not read the log: " + err.Error())
					return
				}
				c.WriteClipboard(log)
				ps.feedback.Set("Log copied")
			})
		}
		ui.Button("Show logs").OnClick(func() {
			if err := os.MkdirAll(ps.logs, 0o700); err == nil {
				_ = ps.open(ps.logs)
			}
		})
		ui.Spacer()
		ui.PrimaryButton("Dismiss").OnClick(ps.dismiss)
	})
	ui.Show(func() bool { return ps.feedback.Get() != "" }, func() {
		ui.Text(ps.feedback).Style(small)
	})
}

// readTail reads the last n bytes of the file at path, starting at a whole character.
func readTail(path string, n int64) (string, error) {
	f, err := os.Open(path) // a log Goggles wrote, named by Goggles
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := max(0, info.Size()-n)
	data := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(data, start); err != nil {
		return "", err
	}
	if start == 0 {
		return string(data), nil
	}
	for len(data) > 0 && !utf8.RuneStart(data[0]) {
		data = data[1:]
	}
	return "…" + string(data), nil
}
