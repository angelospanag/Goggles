package desktop

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"

	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// login is the sign-in screen. GOG only redirects to Galaxy's own address, so the code is caught in
// the app's web view, or pasted by the user from their browser.
type login struct {
	a       *App
	message *ui.Signal[string]
	busy    *ui.Signal[bool]
	// paste is the paste flow, chosen over the web view or for want of one.
	paste   *ui.Signal[bool]
	pasted  *ui.Signal[string]
	loading *ui.Signal[bool]
	host    *ui.Signal[string]
}

func newLogin(a *App, message string) *login {
	return &login{
		a:       a,
		message: ui.NewSignal(message),
		busy:    ui.NewSignal(false),
		paste:   ui.NewSignal(a.window == nil),
		pasted:  ui.NewSignal(""),
		loading: ui.NewSignal(true),
		host:    ui.NewSignal(""),
	}
}

// codeFrom finds the authorization code in pasted text: GOG's redirect address, or the bare code.
func codeFrom(text string) (string, string) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", "Paste the address you were redirected to after signing in."
	case !strings.Contains(text, "/"):
		return text, ""
	}
	if code, ok := auth.CodeFromRedirect(text); ok {
		return code, ""
	}
	return "", "That address has no authorization code in it."
}

func (l *login) submit(text string) {
	code, problem := codeFrom(text)
	if problem != "" {
		l.message.Set(problem)
		return
	}
	l.signIn(code)
}

// signIn exchanges the code for tokens, then shows the home.
func (l *login) signIn(code string) {
	if l.busy.Peek() {
		return
	}
	l.busy.Set(true)
	l.message.Set("")
	go func() {
		_, err := l.a.s.Auth.ExchangeCode(context.Background(), code)
		l.a.post(func() {
			l.busy.Set(false)
			var refused *auth.Error
			switch {
			case err == nil:
				l.a.enter()
			case errors.As(err, &refused):
				l.message.Set("GOG rejected the sign-in: " + err.Error())
			default:
				l.message.Set("Could not reach GOG: " + err.Error())
			}
		})
	}()
}

var (
	loginScreen = s.Of(fill, s.Align(s.Center), s.Justify(s.Center), s.Padding(32))
	loginCard   = s.Of(card, s.MaxWidth(560), s.Width(s.Fill))
	webScreen   = s.Of(fill, s.Align(s.Center), s.Padding(28, 32, 20, 32), s.Gap(14))
	// Fits GOG's sign-in box, about 390 by 555 points. A web view stretches without AlignSelf.
	webFrame = s.Of(
		s.AlignSelf(s.Center),
		s.Width(420),
		s.Grow(1),
		s.MinHeight(320),
		s.MaxHeight(590),
		s.Radius(14),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
	addressPill = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(7), s.Padding(5, 12),
		s.Radius(999), s.Background(pill), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	quietButton = s.Of(s.FontSize(12), s.Background(s.RGBA(0, 0, 0, 0)), s.BorderWidth(0),
		s.TextColor(s.Palette.TextMuted), s.Hover(s.TextColor(s.Palette.Text)))
)

// padlock is drawn rather than the emoji, which renders as a yellow cartoon.
var padlock = ui.MustParseSVG(
	[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 14 16">` +
		`<path d="M4 7V4.6a3 3 0 0 1 6 0V7" fill="none" stroke="currentColor" stroke-width="1.5"/>` +
		`<rect x="1.6" y="7" width="10.8" height="8" rx="1.4" fill="currentColor"/></svg>`),
)

func (l *login) view() {
	ui.Show(l.paste.Get, l.pasteView, l.webView)
}

// webView signs in inside the window, taking the code from the address GOG redirects to.
func (l *login) webView() {
	w, err := l.a.window.NewWebView(mygo.WebViewOptions{
		URL:  l.a.s.Auth.AuthorizationURL(),
		Page: mygo.PageOptions{UserAgentSuffix: safariSuffix()},
	})
	if err != nil {
		// Without a web view, sign-in is by pasting, as on a platform without one.
		l.pasteView()
		return
	}
	ui.OnCleanup(w.Destroy)
	catch := func(address string) bool {
		code, ok := auth.CodeFromRedirect(address)
		if ok {
			l.a.post(func() { l.signIn(code) })
		}
		return ok
	}
	page := w.Page()
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if catch(e.URL) {
			e.PreventDefault()
		}
	})
	page.OnDidNavigate(func(address string) {
		if !catch(address) {
			l.a.post(func() {
				l.loading.Set(true)
				l.host.Set(hostOf(address))
			})
		}
	})
	page.OnDidFinishLoad(func() { l.a.post(func() { l.loading.Set(false) }) })

	ui.Column().Style(webScreen).Children(func() {
		ui.Text("Sign in to GOG").Style(title)
		// The user types a password here, so Goggles itself shows whose page it is.
		ui.Row().Style(addressPill).Children(func() {
			ui.Icon(padlock).Style(s.Height(11))
			ui.Text(func() string { return cmp.Or(l.host.Get(), "login.gog.com") })
			ui.Show(l.loading.Get, func() { ui.Spinner().Style(s.Width(11), s.Height(11)) })
		})
		ui.WebView(w).Style(webFrame)
		ui.Show(func() bool { return l.message.Get() != "" }, func() {
			ui.Text(l.message).Style(errorText, s.MaxWidth(420))
		})
		// The way out if GOG serves a CAPTCHA the embedded view cannot handle.
		ui.Button("Sign in with your browser instead").Style(quietButton).
			OnClick(func() { l.paste.Set(true) })
	})
}

// pasteView signs in through the browser: the user signs in there and pastes back where it landed.
func (l *login) pasteView() {
	c := ui.Current()
	ui.Column().Style(loginScreen).Children(func() {
		ui.Column().Style(loginCard).Children(func() {
			ui.Text("Sign in to GOG").Style(title)
			ui.Text(
				"Goggles opens GOG's sign-in page in your browser. When you finish, the browser lands on a " +
					"blank-looking embed.gog.com page — copy that address and come back.",
			)
			ui.PrimaryButton("Open GOG sign-in").
				OnClick(func() { c.OpenURL(l.a.s.Auth.AuthorizationURL()) })
			ui.Text("Switching accounts? Your browser remembers GOG's last sign-in, so sign out on gog.com " +
				"first or use a private window.").
				Style(small)
			ui.TextInput(l.pasted).
				Placeholder("https://embed.gog.com/on_login_success?origin=client&code=…").
				OnSubmit(func() { l.submit(l.pasted.Peek()) }).
				Label("Address").
				Style(s.Width(s.Fill))
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Button("Paste and sign in").Disabled(l.busy).OnClick(func() {
					text := c.Clipboard().Text()
					l.pasted.Set(text)
					l.submit(text)
				})
				ui.Button("Sign in").Disabled(l.busy).OnClick(func() { l.submit(l.pasted.Peek()) })
				ui.Show(l.busy.Get, func() { ui.Spinner() })
			})
			ui.Show(func() bool { return l.message.Get() != "" }, func() {
				ui.Text(l.message).Style(errorText)
			})
		})
	})
}

func hostOf(address string) string {
	if u, err := url.Parse(address); err == nil {
		return u.Host
	}
	return ""
}

// safariVersion finds the installed Safari's version in its Info.plist.
var safariVersion = regexp.MustCompile(
	`<key>CFBundleShortVersionString</key>\s*<string>([^<]+)</string>`,
)

// safariSuffix makes the web view identify as Safari, since GOG serves unknown browsers more
// CAPTCHAs. Only a suffix to WebKit's own user agent: Cloudflare refuses one at odds with the
// engine.
func safariSuffix() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	plist, err := os.ReadFile("/Applications/Safari.app/Contents/Info.plist")
	if err != nil {
		return ""
	}
	m := safariVersion.FindSubmatch(plist)
	if m == nil {
		return ""
	}
	return "Version/" + string(m[1]) + " Safari/605.1.15"
}
