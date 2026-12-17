package galaxy

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/galaxy/pb"
	"github.com/angelospanag/goggles/internal/gog/account"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
	"google.golang.org/protobuf/proto"
)

const (
	gameClient   = "52472569771423029"
	gameSecret   = "game-secret"
	galaxyUser   = uint64(48485266454929432)
	taggedUser   = userIDKind | galaxyUser
	driftMaster  = uint64(58145658826040)
	secret       = uint64(58145658826041)
	unlockTime   = 1_800_000_000 // 2027-01-15T08:00:00Z
	unlockedBody = `{"date_unlocked":"2027-01-15T08:00:00+00:00"}`
)

const achievementsJSON = `{"total_count":2,"limit":1000,"page_token":"0","achievements_mode":"all_visible","items":[
  {"achievement_id":"58145658826040","achievement_key":"drift_master","name":"Drift Master",
   "description":"Drift.","image_url_locked":"https://example.test/l.png",
   "image_url_unlocked":"https://example.test/u.png","visible":true,
   "date_unlocked":"2026-07-31T15:36:58+0000","rarity":12.5,
   "rarity_level_description":"Rare","rarity_level_slug":"rare"},
  {"achievement_id":"58145658826041","achievement_key":"secret","name":"","description":"",
   "image_url_locked":"","image_url_unlocked":"","visible":false,"date_unlocked":null,
   "rarity":1.5,"rarity_level_description":"Legendary","rarity_level_slug":"legendary"}]}`

const statsJSON = `{"total_count":2,"items":[
  {"stat_id":"111","stat_key":"distance","type":"float","value":12.5,"default_value":0,
   "min_value":0,"max_value":null,"max_change":null,"window":null,"increment_only":true},
  {"stat_id":"222","stat_key":"laps","type":"int","value":3,"max_value":100,"increment_only":false}]}`

// fakeGOG is auth, embed and gameplay.gog.com behind one stub, with a signed-in token store.
type fakeGOG struct {
	t              *testing.T
	tokenStatus    int
	gameplayStatus int
	ledgers        string
	http           *gogtest.Transport
	store          *auth.MemoryStore
	auth           *auth.Service
	service        *Service
}

func newFakeGOG(t *testing.T, tokenStatus, gameplayStatus int, ledgers string) *fakeGOG {
	g := &fakeGOG{t: t, tokenStatus: tokenStatus, gameplayStatus: gameplayStatus, ledgers: ledgers}
	g.http = &gogtest.Transport{Respond: g.respond}
	g.store = auth.NewMemoryStore(&auth.Tokens{
		AccessToken:  "stored-access",
		RefreshToken: "stored-refresh",
		ExpiresAt:    time.Now().Add(time.Hour),
	})
	g.auth = auth.NewService(g.http.Client(), g.store)
	return g
}

func (g *fakeGOG) respond(req *http.Request, _ int) *http.Response {
	switch {
	case req.URL.Host == "auth.gog.com" && g.tokenStatus == http.StatusOK:
		return gogtest.JSON(
			http.StatusOK,
			`{"access_token":"game-access","refresh_token":"game-refresh","expires_in":3600,"user_id":"48485266454929432"}`,
		)
	case req.URL.Host == "auth.gog.com":
		return gogtest.JSON(g.tokenStatus, `{"error":"refused"}`)
	case req.URL.Host == "embed.gog.com":
		return gogtest.JSON(
			http.StatusOK,
			`{"userId":"1","galaxyUserId":"48485266454929432","username":"angelos","isLoggedIn":true}`,
		)
	case req.URL.Host != "gameplay.gog.com":
	case g.gameplayStatus != http.StatusOK:
		return gogtest.JSON(g.gameplayStatus, `{}`)
	case req.Method == http.MethodPost:
		return gogtest.JSON(http.StatusOK, `{}`)
	case strings.HasSuffix(req.URL.Path, "/achievements"):
		return gogtest.JSON(http.StatusOK, achievementsJSON)
	case strings.HasSuffix(req.URL.Path, "/stats"):
		return gogtest.JSON(http.StatusOK, statsJSON)
	}
	return gogtest.JSON(http.StatusNotFound, `{}`)
}

// start runs a Service on a free port until the test ends.
func (g *fakeGOG) start() net.Addr {
	g.t.Helper()
	if g.ledgers == "" {
		g.ledgers = g.t.TempDir()
	}
	c := g.http.Client()
	g.service = &Service{
		Auth:       g.auth,
		Account:    account.New(c),
		Gameplay:   gameplay.NewGalaxy(c),
		LedgerRoot: g.ledgers,
	}
	addr := serve(g.t, g.service.ServeGalaxy)
	// Background sends write the ledger; they finish before its directory goes.
	g.t.Cleanup(func() { _ = g.service.Close() })
	return addr
}

type call struct {
	method, path, authorization, body string
	query                             url.Values
}

func (g *fakeGOG) calls(host string) []call {
	var calls []call
	bodies := g.http.Bodies()
	for i, r := range g.http.Requests() {
		if r.URL.Host == host {
			calls = append(
				calls,
				call{
					r.Method,
					r.URL.Path,
					r.Header.Get("Authorization"),
					string(bodies[i]),
					r.URL.Query(),
				},
			)
		}
	}
	return calls
}

// waitForPost waits for a background send.
func (g *fakeGOG) waitForPost(ending string) call {
	g.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range g.calls("gameplay.gog.com") {
			if c.method == http.MethodPost && strings.HasSuffix(c.path, ending) {
				return c
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	g.t.Fatalf("nothing posted to …%s", ending)
	return call{}
}

func (p *player) ask(t pb.MessageType, n uint32, body proto.Message) {
	p.t.Helper()
	m := Message{Sort: SortCommunication, Type: uint32(t), Seq: seq(n)}
	if body != nil {
		m.Payload = marshal(p.t, body)
	}
	p.send(m)
}

func (p *player) auth(n uint32) {
	p.ask(pb.MessageType_AUTH_INFO_REQUEST, n, &pb.AuthInfoRequest{
		ClientId: proto.String(
			gameClient,
		),
		ClientSecret: proto.String(gameSecret),
		GamePid:      proto.Uint32(4242),
	})
}

// signIn connects a game and signs it in, reading the overlay push and the reply.
func signIn(t *testing.T, addr net.Addr) *player {
	t.Helper()
	game := connect(t, addr)
	game.auth(1)
	game.reply()
	game.reply()
	return game
}

func TestAuthIsAnsweredWithTheGamesOwnTokenAndTheSignedInUser(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	game := connect(t, gog.start())
	game.auth(1)
	if overlay := game.reply(); overlay.Type != uint32(
		pb.MessageType_OVERLAY_STATE_CHANGE_NOTIFICATION,
	) ||
		overlay.ReplyTo != nil {
		t.Errorf("overlay %+v", overlay)
	}
	reply := game.reply()
	var body pb.AuthInfoResponse
	if err := proto.Unmarshal(reply.Payload, &body); err != nil {
		t.Fatal(err)
	}
	if reply.Type != uint32(pb.MessageType_AUTH_INFO_RESPONSE) || *reply.ReplyTo != 1 {
		t.Errorf("%+v", reply)
	}
	if body.GetRefreshToken() != "game-refresh" || body.GetUserId() != taggedUser ||
		body.GetUserName() != "angelos" || body.EnvironmentType == nil {
		t.Errorf("%+v %v", reply, &body)
	}

	// The exchange used the game's credentials and left ours alone.
	tokens := gog.calls("auth.gog.com")
	if len(tokens) != 1 {
		t.Fatalf("%d token requests", len(tokens))
	}
	q := tokens[0].query
	if q.Get("client_id") != gameClient || q.Get("client_secret") != gameSecret ||
		q.Get("grant_type") != "refresh_token" ||
		q.Get("refresh_token") != "stored-refresh" ||
		q.Get("without_new_session") != "1" ||
		q.Has("scope") {
		t.Errorf("query %v", q)
	}
	if stored, _ := gog.store.Load(); stored.RefreshToken != "stored-refresh" {
		t.Errorf("stored %+v", stored)
	}
}

func TestAGameTheAccountDoesNotOwnIsDisconnectedWithoutSigningOut(t *testing.T) {
	gog := newFakeGOG(t, http.StatusForbidden, http.StatusOK, "")
	var signInRequired atomic.Bool
	gog.auth.OnSignInRequired(func() { signInRequired.Store(true) })
	game := connect(t, gog.start())
	game.auth(1)
	game.closed()
	if stored, err := gog.store.Load(); signInRequired.Load() || err != nil ||
		stored.RefreshToken == "" {
		t.Errorf("signed out: %v %v", signInRequired.Load(), err)
	}
}

func TestAFailedExchangeStillIdentifiesTheUser(t *testing.T) {
	gog := newFakeGOG(t, http.StatusServiceUnavailable, http.StatusOK, "")
	game := connect(t, gog.start())
	game.auth(1)
	game.reply()
	var body pb.AuthInfoResponse
	if err := proto.Unmarshal(
		game.reply().Payload,
		&body,
	); err != nil || body.RefreshToken != nil ||
		body.GetUserId() != taggedUser {
		t.Errorf("%v %v", &body, err)
	}
}

func TestRequestsBeforeSignInOrNotHandledGetNoAnswer(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	game := connect(t, gog.start())
	game.ask(pb.MessageType_GET_USER_ACHIEVEMENTS_REQUEST, 1, nil)
	game.auth(2)
	game.reply()
	if r := game.reply(); *r.ReplyTo != 2 {
		t.Errorf("%+v", r)
	}
	if calls := gog.calls("gameplay.gog.com"); len(calls) != 0 {
		t.Errorf("%+v", calls)
	}
	game.ask(pb.MessageType_GET_LEADERBOARDS_REQUEST, 3, nil)
	game.ask(pb.MessageType_GET_USER_STATS_REQUEST, 4, nil)
	if r := game.reply(); *r.ReplyTo != 4 {
		t.Errorf("%+v", r)
	}
}

func TestAchievementsComeFromGOGByTheGamesClientIDAndToken(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	game := signIn(t, gog.start())
	game.ask(
		pb.MessageType_GET_USER_ACHIEVEMENTS_REQUEST,
		2,
		&pb.GetUserAchievementsRequest{UserId: proto.Uint64(taggedUser)},
	)
	reply := game.reply()
	var body pb.GetUserAchievementsResponse
	if err := proto.Unmarshal(reply.Payload, &body); err != nil {
		t.Fatal(err)
	}
	if reply.Type != uint32(pb.MessageType_GET_USER_ACHIEVEMENTS_RESPONSE) || *reply.ReplyTo != 2 ||
		body.GetAchievementsMode() != "all_visible" || len(body.UserAchievements) != 2 {
		t.Fatalf("%+v %v", reply, &body)
	}
	unlocked, locked := body.UserAchievements[0], body.UserAchievements[1]
	if unlocked.GetAchievementId() != driftMaster || unlocked.GetKey() != "drift_master" ||
		unlocked.GetName() != "Drift Master" ||
		!unlocked.GetVisibleWhileLocked() ||
		unlocked.GetRarityLevelSlug() != "rare" ||
		unlocked.GetUnlockTime() != uint32(time.Date(2026, 7, 31, 15, 36, 58, 0, time.UTC).Unix()) {
		t.Errorf("unlocked %v", unlocked)
	}
	if locked.GetAchievementId() != secret || locked.GetVisibleWhileLocked() ||
		locked.UnlockTime != nil {
		t.Errorf("locked %v", locked)
	}
	calls := gog.calls("gameplay.gog.com")
	if len(calls) != 1 ||
		calls[0].path != "/clients/"+gameClient+"/users/"+strconv.FormatUint(
			galaxyUser,
			10,
		)+"/achievements" ||
		calls[0].authorization != "Bearer game-access" {
		t.Errorf("%+v", calls)
	}

	// Another user's are not answered.
	game.ask(
		pb.MessageType_GET_USER_ACHIEVEMENTS_REQUEST,
		3,
		&pb.GetUserAchievementsRequest{UserId: proto.Uint64(userIDKind | 99)},
	)
	game.ask(pb.MessageType_GET_USER_ACHIEVEMENTS_REQUEST, 4, nil)
	if r := game.reply(); *r.ReplyTo != 4 {
		t.Errorf("%+v", r)
	}
	// And only the first request of the session went to GOG.
	if calls := gog.calls("gameplay.gog.com"); len(calls) != 1 {
		t.Errorf("%d requests to GOG", len(calls))
	}
}

func TestStatsComeFromGOGWithTheirTypes(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	game := signIn(t, gog.start())
	game.ask(
		pb.MessageType_GET_USER_STATS_REQUEST,
		2,
		&pb.GetUserStatsRequest{UserId: proto.Uint64(taggedUser)},
	)
	var body pb.GetUserStatsResponse
	if err := proto.Unmarshal(game.reply().Payload, &body); err != nil || len(body.UserStats) != 2 {
		t.Fatalf("%v %v", &body, err)
	}
	distance, laps := body.UserStats[0], body.UserStats[1]
	if distance.GetStatId() != 111 || distance.GetValueType() != pb.ValueType_VALUE_TYPE_FLOAT ||
		distance.GetFloatValue() != 12.5 || !distance.GetIncrementOnly() {
		t.Errorf("distance %v", distance)
	}
	if laps.GetValueType() != pb.ValueType_VALUE_TYPE_INT || laps.GetIntValue() != 3 ||
		laps.GetIntMaxValue() != 100 {
		t.Errorf("laps %v", laps)
	}
}

func TestAnUnlockIsAnsweredAtOnceAndSentToGOGWithItsTime(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	game := signIn(t, gog.start())
	game.ask(
		pb.MessageType_UNLOCK_USER_ACHIEVEMENT_REQUEST,
		2,
		&pb.UnlockUserAchievementRequest{
			AchievementId: proto.Uint64(secret),
			Time:          proto.Uint32(unlockTime),
		},
	)
	if r := game.reply(); r.Type != uint32(pb.MessageType_UNLOCK_USER_ACHIEVEMENT_RESPONSE) {
		t.Errorf("%+v", r)
	}
	post := gog.waitForPost("/achievements/" + strconv.FormatUint(secret, 10))
	if post.path != "/clients/"+gameClient+"/users/"+strconv.FormatUint(
		galaxyUser,
		10,
	)+"/achievements/"+strconv.FormatUint(
		secret,
		10,
	) ||
		post.authorization != "Bearer game-access" ||
		post.body != unlockedBody {
		t.Errorf("%+v", post)
	}
}

func TestAnUnlockAlreadyOnGOGIsNotSentAgain(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	game := signIn(t, gog.start())
	game.ask(pb.MessageType_GET_USER_ACHIEVEMENTS_REQUEST, 2, nil)
	game.reply()
	game.ask(
		pb.MessageType_UNLOCK_USER_ACHIEVEMENT_REQUEST,
		3,
		&pb.UnlockUserAchievementRequest{
			AchievementId: proto.Uint64(driftMaster),
			Time:          proto.Uint32(unlockTime),
		},
	)
	game.reply()
	_ = game.nc.Close()
	_ = gog.service.Close()
	for _, c := range gog.calls("gameplay.gog.com") {
		if c.method == http.MethodPost {
			t.Errorf("sent %+v", c)
		}
	}
}

func TestAnUnlockGOGCouldNotTakeIsSentWhenTheGameNextSignsIn(t *testing.T) {
	ledgers := t.TempDir()
	offline := newFakeGOG(t, http.StatusOK, http.StatusServiceUnavailable, ledgers)
	game := signIn(t, offline.start())
	game.ask(
		pb.MessageType_UNLOCK_USER_ACHIEVEMENT_REQUEST,
		2,
		&pb.UnlockUserAchievementRequest{
			AchievementId: proto.Uint64(secret),
			Time:          proto.Uint32(unlockTime),
		},
	)
	game.reply()
	offline.waitForPost("/achievements/" + strconv.FormatUint(secret, 10))
	_ = offline.service.Close()

	online := newFakeGOG(t, http.StatusOK, http.StatusOK, ledgers)
	signIn(t, online.start())
	if post := online.waitForPost(
		"/achievements/" + strconv.FormatUint(secret, 10),
	); post.body != unlockedBody {
		t.Errorf("%+v", post)
	}
}

func TestOfflineTheGameIsAnsweredFromTheLedgerWithItsOwnUnlocks(t *testing.T) {
	ledgers := t.TempDir()
	first := newFakeGOG(t, http.StatusOK, http.StatusOK, ledgers)
	game := signIn(t, first.start())
	game.ask(pb.MessageType_GET_USER_ACHIEVEMENTS_REQUEST, 2, nil)
	game.reply()
	_ = first.service.Close()

	offline := newFakeGOG(t, http.StatusServiceUnavailable, http.StatusOK, ledgers)
	again := signIn(t, offline.start())
	again.ask(
		pb.MessageType_UNLOCK_USER_ACHIEVEMENT_REQUEST,
		2,
		&pb.UnlockUserAchievementRequest{
			AchievementId: proto.Uint64(secret),
			Time:          proto.Uint32(unlockTime),
		},
	)
	again.reply()
	again.ask(pb.MessageType_GET_USER_ACHIEVEMENTS_REQUEST, 3, nil)
	var body pb.GetUserAchievementsResponse
	if err := proto.Unmarshal(
		again.reply().Payload,
		&body,
	); err != nil ||
		len(body.UserAchievements) != 2 {
		t.Fatalf("%v %v", &body, err)
	}
	for _, a := range body.UserAchievements {
		if a.UnlockTime == nil {
			t.Errorf("not unlocked: %v", a)
		}
	}
	if calls := offline.calls("gameplay.gog.com"); len(calls) != 0 {
		t.Errorf("%+v", calls)
	}
}

func TestStatUpdatesAreSentWhenTheGameDisconnects(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	game := signIn(t, gog.start())
	game.ask(pb.MessageType_UPDATE_USER_STAT_REQUEST, 2, &pb.UpdateUserStatRequest{
		StatId: proto.Uint64(
			222,
		),
		ValueType: pb.ValueType_VALUE_TYPE_INT.Enum(),
		IntValue:  proto.Int32(4),
	})
	if r := game.reply(); r.Type != uint32(pb.MessageType_UPDATE_USER_STAT_RESPONSE) {
		t.Errorf("%+v", r)
	}
	for _, c := range gog.calls("gameplay.gog.com") {
		if c.method == http.MethodPost {
			t.Fatalf("sent before the game left: %+v", c)
		}
	}
	_ = game.nc.Close()
	post := gog.waitForPost("/stats/222")
	if post.path != "/clients/"+gameClient+"/users/"+strconv.FormatUint(
		galaxyUser,
		10,
	)+"/stats/222" ||
		post.body != `{"value":4}` {
		t.Errorf("%+v", post)
	}
}

func TestTheUserIsLookedUpOnceHoweverManyGamesSignIn(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	addr := gog.start()
	signIn(t, addr)
	signIn(t, addr)
	if calls := gog.calls("embed.gog.com"); len(calls) != 1 {
		t.Errorf("%d lookups", len(calls))
	}
}

func TestWaitingForSyncsWithNoneRunningReturnsAtOnce(t *testing.T) {
	s := &Service{}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := s.WaitForSyncs(ctx); err != nil {
		t.Error(err)
	}
}
