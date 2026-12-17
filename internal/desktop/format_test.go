package desktop

import (
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/cloudsave"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
	"github.com/angelospanag/goggles/internal/library"
)

func TestAgo(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		before time.Duration
		want   string
	}{
		{0, "just now"},
		{-time.Hour, "just now"}, // a clock running ahead is not the future
		{time.Second, "1 second ago"},
		{90 * time.Second, "1 minute ago"},
		{3 * time.Hour, "3 hours ago"},
		{36 * time.Hour, "1 day ago"},
		{15 * 24 * time.Hour, "2 weeks ago"},
		{70 * 24 * time.Hour, "2 months ago"},
		{800 * 24 * time.Hour, "2 years ago"},
	}
	for _, tt := range tests {
		if got := ago(now.Add(-tt.before), now); got != tt.want {
			t.Errorf("ago(%v) = %q, want %q", tt.before, got, tt.want)
		}
	}
}

func TestFormats(t *testing.T) {
	tests := []struct{ got, want string }{
		{plural(1, "file"), "1 file"},
		{plural(0, "file"), "0 files"},
		{downloadTime(8300 * time.Millisecond), "8.3 s"},
		{downloadTime(125 * time.Second), "2 min 5 s"},
		{timeLeft(0.5), ""},
		{timeLeft(30), " · under a minute left"},
		{timeLeft(61), " · 2 min left"},
		{timeLeft(5400), " · 1.5 h left"},
		{timePlayed(0), "Less than a minute"},
		{timePlayed(1), "1 minute"},
		{timePlayed(45), "45 minutes"},
		{timePlayed(120), "2 hours"},
		{timePlayed(210), "3.5 hours"},
		{shortPlaytime(45), "45m"},
		{shortPlaytime(200), "3h 20m"},
		{stars(0), ""},
		{stars(3), "★★★☆☆"},
		{stars(9), "★★★★★"},
		{starsTip(4), "Community rating on GOG: 4 out of 5"},
		{platformName("osx"), "macOS"},
		{platformName("windows"), "Windows"},
		{platformList(library.Windows | library.Mac), "Windows · Mac"},
		{rarity("Uncommon", 18.9), "Uncommon · 18.9%"},
		{rarity("", 4), "4%"},
		{rarity("", 0), ""},
		{joinNonEmpty("a", " ", "", "b"), "a · b"},
	}
	for i, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%d: got %q, want %q", i, tt.got, tt.want)
		}
	}
}

func TestCodeFrom(t *testing.T) {
	tests := []struct{ text, code, problem string }{
		{"", "", "Paste the address you were redirected to after signing in."},
		{"  abc123 \n", "abc123", ""},
		{"https://embed.gog.com/on_login_success?origin=client&code=xyz", "xyz", ""},
		{
			"https://embed.gog.com/on_login_success?origin=client",
			"",
			"That address has no authorization code in it.",
		},
		{
			"https://example.com/on_login_success?code=xyz",
			"",
			"That address has no authorization code in it.",
		},
	}
	for _, tt := range tests {
		code, problem := codeFrom(tt.text)
		if code != tt.code || problem != tt.problem {
			t.Errorf(
				"codeFrom(%q) = %q, %q; want %q, %q",
				tt.text,
				code,
				problem,
				tt.code,
				tt.problem,
			)
		}
	}
}

func TestDescribeSync(t *testing.T) {
	tests := []struct {
		r    cloudsave.Result
		want string
	}{
		{cloudsave.Result{}, "GOG keeps no cloud saves for this game on this platform"},
		{cloudsave.Result{Enabled: true}, "Saves are in sync"},
		{
			cloudsave.Result{Enabled: true, Conflicts: []string{"a"}},
			"1 file changed both here and in the cloud since the last sync. Choose which to keep.",
		},
		{
			cloudsave.Result{
				Enabled:    true,
				Uploaded:   []string{"a", "b"},
				Downloaded: []string{"c"},
			},
			"Saves synced: uploaded 2 files, downloaded 1 file",
		},
		{
			cloudsave.Result{Enabled: true, Unresolved: []string{"a", "b"}},
			"Saves are in sync (2 save locations have no folder on this computer)",
		},
		{
			cloudsave.Result{
				Enabled:    true,
				Downloaded: []string{"c"},
				Before:     &cloudsave.Snapshot{},
			},
			"Saves synced: downloaded 1 file. What it replaced can be brought back with Restore saves",
		},
	}
	for _, tt := range tests {
		if got := describeSync(tt.r); got != tt.want {
			t.Errorf("describeSync(%+v) = %q, want %q", tt.r, got, tt.want)
		}
	}
}

func TestActivityGroupsUnlocksByDayNewestFirst(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC) }
	st := &library.Stats{Unlocked: []gameplay.Achievement{
		{Key: "first", UnlockedAt: at(10, 9)},
		{Name: "Third", UnlockedAt: at(13, 20)},
		{Name: "Second", UnlockedAt: at(10, 22), ImageURLUnlocked: "https://example.com/2.png"},
		{Name: "Never"},
	}}
	days := activity(st, now)
	if len(days) != 2 {
		t.Fatalf("%d days: %+v", len(days), days)
	}
	if days[0].day != "2026-12-13" || days[0].summary != "Earned 1 achievement" ||
		days[0].ago != "16 hours ago" {
		t.Errorf("first day %+v", days[0])
	}
	want := []achievement{{"Second", "https://example.com/2.png"}, {"first", ""}}
	if days[1].summary != "Earned 2 achievements" || len(days[1].achievements) != 2 ||
		days[1].achievements[0] != want[0] || days[1].achievements[1] != want[1] {
		t.Errorf("second day %+v", days[1])
	}
	if activity(nil, now) != nil {
		t.Error("no stats has activity")
	}
}

func TestGogLink(t *testing.T) {
	tests := []struct{ link, want string }{
		{"https://www.gog.com/forum/tyranny", "https://www.gog.com/forum/tyranny"},
		{"https://gog.com/x", "https://gog.com/x"},
		{"http://www.gog.com/forum", ""},
		{"https://gog.com.example.com/", ""},
		{"javascript:alert(1)", ""},
	}
	for _, tt := range tests {
		if got := gogLink(tt.link); got != tt.want {
			t.Errorf("gogLink(%q) = %q, want %q", tt.link, got, tt.want)
		}
	}
	if got := absoluteURL("//images.gog-statics.com/a"); got != "https://images.gog-statics.com/a" {
		t.Errorf("absoluteURL %q", got)
	}
}
