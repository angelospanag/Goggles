package desktop

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/library"
)

// ago says how long before now t was: "just now", "1 hour ago", "3 weeks ago".
func ago(t, now time.Time) string {
	units := []struct {
		size float64
		name string
	}{
		{60, "second"},
		{60, "minute"},
		{24, "hour"},
		{7, "day"},
		{4.345, "week"},
		{12, "month"},
		{math.Inf(1), "year"},
	}
	v := max(0, now.Sub(t).Seconds())
	for _, u := range units {
		if v < u.size {
			n := int(v)
			if n <= 0 {
				return "just now"
			}
			return plural(n, u.name) + " ago"
		}
		v /= u.size
	}
	return ""
}

// plural writes n things: "1 file", "3 files".
func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return strconv.Itoa(n) + " " + thing + "s"
}

// downloadTime writes how long a download took: "2 min 5 s", "8.3 s".
func downloadTime(d time.Duration) string {
	if d >= time.Minute {
		return fmt.Sprintf("%d min %d s", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

// timeLeft writes what remains of a download, to follow its speed: " · 4 min left".
func timeLeft(seconds float64) string {
	switch {
	case seconds < 1:
		return ""
	case seconds < 60:
		return " · under a minute left"
	case seconds < 3600:
		return fmt.Sprintf(" · %.0f min left", math.Ceil(seconds/60))
	default:
		return fmt.Sprintf(" · %.1f h left", seconds/3600)
	}
}

// timePlayed writes time played for a game's page: "Less than a minute", "12 minutes", "3.5 hours".
func timePlayed(minutes int) string {
	switch {
	case minutes < 1:
		return "Less than a minute"
	case minutes == 1:
		return "1 minute"
	case minutes < 60:
		return strconv.Itoa(minutes) + " minutes"
	default:
		return trimZero(float64(minutes)/60) + " hours"
	}
}

// shortPlaytime writes time played for a list column: "3h 20m", "45m".
func shortPlaytime(minutes int) string {
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dm", minutes)
}

// trimZero writes v to one decimal, without a trailing ".0".
func trimZero(v float64) string {
	return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0")
}

// stars draws a community rating of whole stars out of five: "★★★☆☆", "" for none.
func stars(rating int) string {
	if rating <= 0 {
		return ""
	}
	rating = min(rating, 5)
	return strings.Repeat("★", rating) + strings.Repeat("☆", 5-rating)
}

// starsTip explains stars, since GOG's rating is the community's, not the user's.
func starsTip(rating int) string {
	if rating <= 0 {
		return ""
	}
	return fmt.Sprintf("Community rating on GOG: %d out of 5", min(rating, 5))
}

// platformName writes a build's platform as people do.
func platformName(os string) string {
	switch os {
	case "osx":
		return "macOS"
	case "linux":
		return "Linux"
	default:
		return "Windows"
	}
}

// platformList writes the platforms a game ships for: "Windows · Mac".
func platformList(p library.Platforms) string {
	return strings.ReplaceAll(p.String(), "/", " · ")
}

// rarity writes GOG's banding of how many players have an achievement: "Uncommon · 18.9%".
func rarity(level string, percent float64) string {
	switch {
	case level != "" && percent > 0:
		return level + " · " + trimZero(percent) + "%"
	case level != "":
		return level
	case percent > 0:
		return trimZero(percent) + "%"
	default:
		return ""
	}
}

// joinNonEmpty joins the parts that say something with " · ".
func joinNonEmpty(parts ...string) string {
	kept := parts[:0:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}
