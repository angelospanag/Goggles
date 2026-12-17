package desktop

import (
	"github.com/angelospanag/goggles/internal/settings"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The violet is the app icon's; amber marks what wants attention. Surfaces are tinted violet.
var (
	violet    = s.Hex("#5B3FD0")
	amber     = s.Hex("#F2A33A")
	installed = s.Hex("#2E9D6A")
	danger    = s.Hex("#E5677A")

	// The colours mygo's palette has no place for, light and dark.
	barColour    = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1A1724"))
	raised       = s.LightDark(s.Hex("#EFECF8"), s.Hex("#282436"))
	subtle       = s.LightDark(s.RGBA(0, 0, 0, 0.07), s.RGBA(255, 255, 255, 0.1))
	accentText   = s.LightDark(s.Hex("#4A2FBF"), s.Hex("#B9A6FF"))
	pill         = s.LightDark(s.Hex("#E6E0FA"), s.Hex("#352F4A"))
	pageBackdrop = s.Hex("#14121C")
)

// lightTheme and darkTheme are mygo's own, in Goggles' colours.
func lightTheme() *ui.Theme {
	t := ui.LightTheme()
	t.Background = s.Hex("#F7F6FB")
	t.Surface = s.Hex("#FFFFFF")
	t.SurfaceHover = s.Hex("#EFECF8")
	t.SurfacePressed = s.Hex("#E6E0FA")
	t.Border = s.Hex("#E2DEEF")
	t.Accent = violet
	t.AccentHover = s.Hex("#4E34BC")
	t.AccentPressed = s.Hex("#432CA6")
	t.Warning = amber
	t.Success = installed
	t.Danger = danger
	t.Selection = s.RGBA(91, 63, 208, 0.25)
	t.Focus = s.RGBA(91, 63, 208, 0.55)
	t.Radius = 8
	return t
}

func darkTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Background = pageBackdrop
	t.Surface = s.Hex("#1E1B29")
	t.SurfaceHover = s.Hex("#282436")
	t.SurfacePressed = s.Hex("#352F4A")
	t.Border = s.Hex("#2E2A3D")
	t.Accent = s.Hex("#6E54E0")
	t.AccentHover = s.Hex("#8169E6")
	t.AccentPressed = violet
	t.Warning = amber
	t.Success = installed
	t.Danger = danger
	t.Selection = s.RGBA(110, 84, 224, 0.4)
	t.Focus = s.RGBA(185, 166, 255, 0.6)
	t.Radius = 8
	return t
}

// applyTheme puts the chosen theme on the window: both, for the system to choose between, or one.
func applyTheme(c *ui.Context, t settings.Theme) {
	switch t {
	case settings.Dark:
		c.SetTheme(darkTheme())
	case settings.Light:
		c.SetTheme(lightTheme())
	default:
		c.SetThemes(lightTheme(), darkTheme())
	}
}

// Shared looks.
var (
	fill      = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))
	muted     = s.TextColor(s.Palette.TextMuted)
	small     = s.Of(s.FontSize(12), muted)
	heading   = s.Of(s.FontSize(22), s.FontWeight(s.Bold), s.Margin(4, 0, 6, 0))
	title     = s.Of(s.FontSize(26), s.FontWeight(s.Bold))
	errorText = s.Of(s.TextColor(s.Palette.Danger))
	// overline labels a group of options: "STATUS", "SORT BY".
	overline   = s.Of(s.FontSize(10), s.FontWeight(s.Semibold), muted, s.LetterSpacing(0.6))
	pillButton = s.Of(s.Radius(999), s.Padding(6, 14))
	card       = s.Of(s.Background(s.Palette.Surface), s.Radius(12), s.Padding(24), s.Gap(14),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	warningBox = s.Of(
		s.Background(amber.Alpha(0.14)),
		s.BorderWidth(1),
		s.BorderColor(amber.Alpha(0.5)),
		s.Radius(10),
		s.Padding(14),
		s.Gap(8),
	)
	badgeBase = s.Of(s.Padding(3, 8), s.Radius(6), s.FontSize(11), s.FontWeight(s.Bold),
		s.TextColor(s.Hex("#FFFFFF")))
)

// badge draws a small label in colour, as the tiles' "Installed" and "Update".
func badge(text string, colour s.Color) ui.Element {
	return ui.Text(text).Style(badgeBase, s.Background(colour))
}
