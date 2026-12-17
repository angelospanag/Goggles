package galaxy

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog/gameplay"
)

const (
	ledgerUser   = 48485266454929432
	ledgerClient = "52472569771423029"
)

var (
	earlier = time.Date(2026, 7, 31, 15, 36, 58, 0, time.UTC)
	later   = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
)

func online(items ...gameplay.GalaxyAchievement) gameplay.GalaxyAchievements {
	return gameplay.GalaxyAchievements{Mode: "all_visible", Items: items}
}

func TestPendingChangesSurviveAReload(t *testing.T) {
	root := t.TempDir()
	l := loadLedger(root, ledgerUser, ledgerClient)
	l.replaceAchievements(online(gameplay.GalaxyAchievement{ID: 1, Key: "first"}))
	l.unlock(1, later)
	l.updateStat(7, gameplay.StatInt, 3)
	if err := l.save(); err != nil {
		t.Fatal(err)
	}
	r := loadLedger(root, ledgerUser, ledgerClient)
	achievements, stats := r.changes()
	if !r.hasAchievements || len(achievements) != 1 || !achievements[0].UnlockedAt.Equal(later) ||
		len(stats) != 1 ||
		stats[0].Value != 3 {
		t.Errorf("%+v %+v", achievements, stats)
	}
}

func TestTheStoredShapeOfALedger(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "48485266454929432", ledgerClient+".json")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	// As ledgers on disk have them, down to the seven fractional digits.
	if err := os.WriteFile(
		path,
		[]byte(
			`{"version":1,"achievementsMode":"all_visible","hasAchievements":true,"hasStats":true,
	  "achievements":[{"id":1,"key":"first","name":"First","description":"","imageUrlLocked":"","imageUrlUnlocked":"","visibleWhileLocked":true,"unlockedAt":"2026-12-05T10:00:00.1234567+00:00","rarity":12.5,"rarityLevelDescription":"Rare","rarityLevelSlug":"rare"},
	                  {"id":2,"key":"second","name":"","description":"","imageUrlLocked":"","imageUrlUnlocked":"","visibleWhileLocked":false,"unlockedAt":null,"rarity":0,"rarityLevelDescription":"","rarityLevelSlug":""}],
	  "stats":[{"id":7,"key":"airborne","type":1,"value":2.5,"defaultValue":null,"minValue":0,"maxValue":null,"maxChange":null,"window":null,"incrementOnly":false}],
	  "pendingAchievements":[1],"pendingStats":[7]}`,
		),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	l := loadLedger(root, ledgerUser, ledgerClient)
	if len(l.achievements) != 2 || l.achievements[0].UnlockedAt.IsZero() ||
		!l.achievements[1].UnlockedAt.IsZero() {
		t.Fatalf("%+v", l.achievements)
	}
	if len(l.stats) != 1 || l.stats[0].Type != gameplay.StatFloat || *l.stats[0].MinValue != 0 ||
		!l.pending() {
		t.Fatalf("%+v", l.stats)
	}
	// And written back the same way.
	if err := l.save(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	for _, want := range []string{`"type": 1`, `"unlockedAt": null`, `"version": 1`, `"defaultValue": null`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("no %s in %s", want, data)
		}
	}
}

func TestGOGIsTheTruthExceptWhereAChangeHasNotReachedIt(t *testing.T) {
	l := loadLedger(t.TempDir(), ledgerUser, ledgerClient)
	l.replaceAchievements(
		online(gameplay.GalaxyAchievement{ID: 1}, gameplay.GalaxyAchievement{ID: 2}),
	)
	l.unlock(1, later)
	l.replaceAchievements(
		online(
			gameplay.GalaxyAchievement{ID: 1, Name: "renamed"},
			gameplay.GalaxyAchievement{ID: 2, UnlockedAt: earlier},
		),
	)
	if a := l.achievements; len(a) != 2 || a[0].Name != "renamed" ||
		!a[0].UnlockedAt.Equal(later) ||
		!a[1].UnlockedAt.Equal(earlier) {
		t.Errorf("%+v", a)
	}
	// A pending change to an achievement GOG no longer lists can never be sent.
	l.replaceAchievements(online(gameplay.GalaxyAchievement{ID: 2}))
	if l.pending() {
		t.Error("still pending")
	}
}

func TestAnUnlockKeepsItsFirstDate(t *testing.T) {
	l := loadLedger(t.TempDir(), ledgerUser, ledgerClient)
	l.replaceAchievements(online(gameplay.GalaxyAchievement{ID: 1, UnlockedAt: earlier}))
	if l.unlock(1, later) || l.pending() {
		t.Error("unlocked again")
	}
}

func TestAChangeMadeWhileTheLastWasBeingSentStaysPending(t *testing.T) {
	l := loadLedger(t.TempDir(), ledgerUser, ledgerClient)
	l.updateStat(7, gameplay.StatInt, 3)
	_, sent := l.changes()
	l.updateStat(7, gameplay.StatInt, 4)
	l.markSent(nil, sent)
	if _, stats := l.changes(); len(stats) != 1 || stats[0].Value != 4 {
		t.Errorf("%+v", stats)
	}
}

func TestAClearIsAChangeToSend(t *testing.T) {
	l := loadLedger(t.TempDir(), ledgerUser, ledgerClient)
	l.replaceAchievements(online(gameplay.GalaxyAchievement{ID: 1, UnlockedAt: earlier}))
	if !l.clear(1) {
		t.Fatal("not cleared")
	}
	if a, _ := l.changes(); len(a) != 1 || !a[0].UnlockedAt.IsZero() {
		t.Errorf("%+v", a)
	}
}

func TestStatsThatAreNotNumbersAreRefused(t *testing.T) {
	l := loadLedger(t.TempDir(), ledgerUser, ledgerClient)
	if l.updateStat(7, gameplay.StatFloat, math.NaN()) || l.pending() {
		t.Error("took NaN")
	}
}

func TestAClientIDThatIsNotANumberNeverBecomesAPath(t *testing.T) {
	for _, id := range []string{"../../escape", ""} {
		root := t.TempDir()
		l := loadLedger(root, ledgerUser, id)
		l.updateStat(7, gameplay.StatInt, 3)
		if err := l.save(); err != nil || l.path != "" {
			t.Errorf("%q: %v, %s", id, err, l.path)
		}
		if entries, _ := os.ReadDir(root); len(entries) != 0 {
			t.Errorf("%q wrote %v", id, entries)
		}
	}
}

func TestAnUnreadableLedgerReadsAsEmpty(t *testing.T) {
	root := t.TempDir()
	l := loadLedger(root, ledgerUser, ledgerClient)
	_ = os.MkdirAll(filepath.Dir(l.path), 0o700)
	_ = os.WriteFile(l.path, []byte("{ not json"), 0o600)
	if r := loadLedger(
		root,
		ledgerUser,
		ledgerClient,
	); r.hasAchievements ||
		len(r.achievements) != 0 {
		t.Error("read garbage")
	}
}
