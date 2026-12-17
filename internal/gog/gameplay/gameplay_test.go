package gameplay

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

func achievements(t *testing.T, tr *gogtest.Transport) Achievements {
	t.Helper()
	a, err := New(tr.Client()).Achievements(t.Context(), 123, 456)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func keys(items []Achievement) []string {
	out := make([]string, len(items))
	for i, a := range items {
		out[i] = a.Key
	}
	return out
}

func TestSortedPutsUnlockedFirstThenLockedByName(t *testing.T) {
	older := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	a := Achievements{Items: []Achievement{
		{Key: "locked-b", Name: "Zebra"},
		{Key: "unlocked-old", Name: "Old One", UnlockedAt: older},
		{Key: "locked-a", Name: "Apple"},
		{Key: "unlocked-new", Name: "New One", UnlockedAt: newer},
	}}
	if got := keys(
		a.Sorted(),
	); !slices.Equal(
		got,
		[]string{"unlocked-new", "unlocked-old", "locked-a", "locked-b"},
	) {
		t.Errorf("order %q", got)
	}
}

func TestAchievementsReadRarityAndLoseStrayEscapes(t *testing.T) {
	// As OCTOPATH TRAVELER II sends them, captured 2026-12-05.
	a := achievements(t, gogtest.Answer(200, `{"total_count": 1, "items": [{
	  "achievement_key": "JOB", "visible": true, "name": "Master of Your Craft",
	  "description": "Learned a job\\'s divine skill.", "rarity": 18.9,
	  "rarity_level_description": "Uncommon", "rarity_level_slug": "uncommon"}]}`))
	got := a.Items[0]
	if got.Description != "Learned a job's divine skill." || got.Rarity != 18.9 ||
		got.RarityLevel != "Uncommon" {
		t.Errorf("achievement %+v", got)
	}
}

func TestAchievementsAreUnlockedByTheirDate(t *testing.T) {
	tr := gogtest.Answer(200, `{"total_count": 3, "items": [
	  {"achievement_key": "a", "name": "A", "date_unlocked": "2026-08-20T10:00:00+0000"},
	  {"achievement_key": "b", "name": "B", "date_unlocked": "2026-08-22T10:00:00+0000"},
	  {"achievement_key": "c", "name": "C", "date_unlocked": null}]}`)
	a := achievements(t, tr)
	if a.Total != 3 || len(a.Items) != 3 {
		t.Errorf("achievements %+v", a)
	}
	if tr.URLs()[0] != "https://gameplay.gog.com/clients/123/users/456/achievements" {
		t.Errorf("url %s", tr.URLs()[0])
	}
	if got := keys(a.Unlocked()); !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("unlocked %q", got)
	}
}

func TestAchievementsKeepTheVisibleFlag(t *testing.T) {
	a := achievements(t, gogtest.Answer(200, `{"total_count": 2, "items": [
	  {"achievement_key": "secret", "name": "???", "visible": false},
	  {"achievement_key": "public", "name": "Public", "visible": true}]}`))
	if a.Items[0].Visible || !a.Items[1].Visible {
		t.Errorf("items %+v", a.Items)
	}
}

func TestAnUnreadableDateIsNotUnlocked(t *testing.T) {
	a := achievements(
		t,
		gogtest.Answer(
			200,
			`{"total_count": 1, "items": [{"achievement_key": "a", "date_unlocked": "not-a-real-date"}]}`,
		),
	)
	if len(a.Unlocked()) != 0 {
		t.Errorf("unlocked %+v", a.Unlocked())
	}
}

func TestAchievementsWalkPagesByToken(t *testing.T) {
	tr := &gogtest.Transport{Respond: func(_ *http.Request, call int) *http.Response {
		if call == 1 {
			return gogtest.JSON(
				200,
				`{"total_count":2,"page_token":"next","items":[{"achievement_key":"a"}]}`,
			)
		}
		return gogtest.JSON(200, `{"total_count":2,"items":[{"achievement_key":"b"}]}`)
	}}
	a := achievements(t, tr)
	if len(a.Items) != 2 || tr.Calls() != 2 ||
		tr.Requests()[1].URL.Query().Get("page_token") != "next" {
		t.Errorf("%d items after %d calls: %q", len(a.Items), tr.Calls(), tr.URLs())
	}
}

func TestAchievementsStopOnASentinelTokenOnceTheTotalIsReached(t *testing.T) {
	// Confirmed live: GOG can send page_token "0" on a page that held everything.
	tr := gogtest.Answer(
		200,
		`{"total_count":2,"page_token":"0","items":[{"achievement_key":"a"},{"achievement_key":"b"}]}`,
	)
	if a := achievements(t, tr); len(a.Items) != 2 || tr.Calls() != 1 {
		t.Errorf("%d items after %d calls", len(a.Items), tr.Calls())
	}
}

func TestAchievementsStopAtMaxPagesOnARepeatingToken(t *testing.T) {
	tr := gogtest.Answer(200, `{"total_count":1,"page_token":"again","items":[]}`)
	achievements(t, tr)
	if tr.Calls() != maxPages {
		t.Errorf("%d calls", tr.Calls())
	}
}

func TestAchievementsReportARefusal(t *testing.T) {
	_, err := New(
		gogtest.Answer(http.StatusUnauthorized, `{"error":"invalid_token"}`).Client(),
	).Achievements(t.Context(), 1, 2)
	if err == nil {
		t.Error("no error")
	}
}

func TestPlaytime(t *testing.T) {
	for _, tc := range []struct {
		body    string
		minutes int
		ok      bool
	}{
		{`{"time_sum": 300}`, 300, true},
		{`{"sessions": [{"time": 30}, {"time": 45}]}`, 75, true},
		{`{"something_else_entirely": 42}`, 0, false},
	} {
		tr := gogtest.Answer(200, tc.body)
		minutes, ok, err := New(tr.Client()).Playtime(t.Context(), 1, 2)
		if err != nil || minutes != tc.minutes || ok != tc.ok {
			t.Errorf("%s: %d, %v, %v", tc.body, minutes, ok, err)
		}
		if tr.URLs()[0] != "https://gameplay.gog.com/games/1/users/2/sessions" {
			t.Errorf("url %s", tr.URLs()[0])
		}
	}
}

func TestPostSessionSendsTheStartAndMinutes(t *testing.T) {
	tr := gogtest.Answer(http.StatusCreated, "")
	started := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if err := New(
		tr.Client(),
	).PostSession(t.Context(), 1136126792, 48485266454929432, started, 42); err != nil {
		t.Fatal(err)
	}
	var body map[string]int64
	_ = json.Unmarshal(tr.Bodies()[0], &body)
	if body["session_date"] != started.Unix() || body["time"] != 42 ||
		tr.Requests()[0].Method != http.MethodPost {
		t.Errorf("body %v", body)
	}
}

func TestGalaxyClientSignsWithTheGamesTokenAndReadsIDs(t *testing.T) {
	tr := gogtest.Answer(200, `{"total_count": 1, "achievements_mode": "all_visible", "items": [{
	  "achievement_id": "58411427196734396", "achievement_key": "VICIOUS", "name": "Vicious Sisters",
	  "visible": true, "date_unlocked": "2026-12-05T10:00:00+0000", "rarity": 3.5}]}`)
	a, err := NewGalaxy(
		tr.Client(),
	).Achievements(t.Context(), "52967903085470967", 48485266454929432, "game-token")
	if err != nil {
		t.Fatal(err)
	}
	if a.Mode != "all_visible" || a.Items[0].ID != 58411427196734396 ||
		a.Items[0].UnlockedAt.IsZero() {
		t.Errorf("achievements %+v", a)
	}
	if got := tr.Authorizations(); !slices.Equal(got, []string{"Bearer game-token"}) {
		t.Errorf("authorizations %q", got)
	}
	if tr.URLs()[0] != "https://gameplay.gog.com/clients/52967903085470967/users/48485266454929432/achievements" {
		t.Errorf("url %s", tr.URLs()[0])
	}
}

func TestGalaxyClientWritesAsCometDoes(t *testing.T) {
	tr := gogtest.Answer(200, "{}")
	c := NewGalaxy(tr.Client())
	when := time.Date(2026, 12, 5, 10, 0, 0, 0, time.FixedZone("", 3600))
	if err := c.SetAchievement(t.Context(), "1", 2, 3, when, "t"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetAchievement(t.Context(), "1", 2, 3, time.Time{}, "t"); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateStat(
		t.Context(),
		"1",
		2,
		Stat{ID: 4, Type: StatInt, Value: 7},
		"t",
	); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateStat(
		t.Context(),
		"1",
		2,
		Stat{ID: 5, Type: StatFloat, Value: 1.5},
		"t",
	); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`{"date_unlocked":"2026-12-05T09:00:00+00:00"}`,
		`{"date_unlocked":null}`,
		`{"value":7}`,
		`{"value":1.5}`,
	}
	for i, body := range tr.Bodies() {
		if string(body) != want[i] {
			t.Errorf("body %d: %s", i, body)
		}
	}
	if tr.URLs()[2] != "https://gameplay.gog.com/clients/1/users/2/stats/4" {
		t.Errorf("url %s", tr.URLs()[2])
	}
}

func TestGalaxyStatsReadTheirTypes(t *testing.T) {
	tr := gogtest.Answer(200, `{"items": [
	  {"stat_id": "1", "stat_key": "TimeAirborneInFreeRoam", "type": "float", "value": 12.5, "min_value": 0},
	  {"stat_id": "2", "stat_key": "Laps", "type": "INT", "value": 3},
	  {"stat_id": "3", "stat_key": "Rate", "type": "avgrate", "value": 0.5, "window": 60}]}`)
	stats, err := NewGalaxy(tr.Client()).Stats(t.Context(), "1", 2, "t")
	if err != nil {
		t.Fatal(err)
	}
	if stats[0].Type != StatFloat || stats[1].Type != StatInt || stats[2].Type != StatAverageRate ||
		stats[0].MinValue == nil || *stats[2].Window != 60 {
		t.Errorf("stats %+v", stats)
	}
}
