package galaxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/galaxy/pb"
	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/account"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
	"google.golang.org/protobuf/proto"
)

const (
	// userIDKind marks a Galaxy id as a user's: an id's top byte is its kind (Comet's IDType).
	userIDKind = uint64(2) << 56
	// language is passed to the SDK with achievements; Comet sends its configured locale.
	language = "en-US"
	// exchangeRetry is how long to wait after a failed token exchange, or an offline game would
	// wait on one per message.
	exchangeRetry = time.Minute
	// tokenSkew renews a game's token this long before GOG says it expires.
	tokenSkew = 5 * time.Minute
	// shutdownGrace is how long Close waits for changes on their way to GOG; the rest stay pending.
	shutdownGrace = 10 * time.Second
)

// Service answers a game's Galaxy SDK: sign-in, achievements and stats. Anything else gets silence,
// as from Comet.
//
// Games are answered from a ledger, refreshed from GOG once a session. Changes go to the ledger
// first and to GOG in the background, so a game never waits on the network and an offline unlock is
// not lost.
//
// DELETE_USER_*, which wipes a game's progress on GOG, is left unanswered on purpose.
//
// A Service remembers who is signed in; make a new one for another account.
type Service struct {
	Auth *auth.Service
	// Gameplay must not sign requests with Galaxy's token: the game's own goes on each call.
	Account  *account.Client
	Gameplay *gameplay.GalaxyClient
	// LedgerRoot holds each game's ledger: {root}/{galaxyUserId}/{clientId}.json.
	LedgerRoot string
	Log        *slog.Logger

	once  sync.Once
	mu    sync.Mutex // guards games and conns
	games map[string]*game
	conns map[*Conn]*game

	userMu sync.Mutex // serialises fetching the user, and guards user
	user   *user

	stop      context.Context // ends background syncs on Close
	cancel    context.CancelFunc
	syncMu    sync.Mutex
	syncing   int
	syncsIdle chan struct{} // closed whenever syncing is 0
}

type user struct {
	galaxyID uint64
	name     string
}

// game is one game, by client id, shared by every connection it opens so it has one ledger.
type game struct {
	clientID string
	userID   uint64

	mu                  sync.Mutex // guards everything below but the sync flags
	client              auth.Client
	openID              bool
	token               auth.Tokens
	exchangeFailed      time.Time
	ledger              *ledger
	achievementsFetched bool
	statsFetched        bool

	syncMu      sync.Mutex
	syncRunning bool
	syncAgain   bool
}

func (s *Service) init() {
	s.once.Do(func() {
		s.games = map[string]*game{}
		s.conns = map[*Conn]*game{}
		s.stop, s.cancel = context.WithCancel(context.Background())
		s.syncsIdle = make(chan struct{})
		close(s.syncsIdle)
		if s.Log == nil {
			s.Log = slog.New(slog.DiscardHandler)
		}
	})
}

// ServeGalaxy implements Handler.
func (s *Service) ServeGalaxy(ctx context.Context, c *Conn, m Message) (*Message, error) {
	s.init()
	if m.Sort != SortCommunication {
		return nil, nil // no reply is an answer
	}
	t := pb.MessageType(m.Type) // compared against the protocol's own numbers
	if t == pb.MessageType_AUTH_INFO_REQUEST {
		return s.authInfo(ctx, c, m)
	}
	// Everything else needs a game signed in on this connection.
	s.mu.Lock()
	g := s.conns[c]
	s.mu.Unlock()
	if g == nil {
		return nil, nil // no reply is an answer
	}
	switch t {
	case pb.MessageType_GET_USER_ACHIEVEMENTS_REQUEST:
		return s.achievements(ctx, g, m)
	case pb.MessageType_UNLOCK_USER_ACHIEVEMENT_REQUEST:
		return s.unlock(g, m)
	case pb.MessageType_CLEAR_USER_ACHIEVEMENT_REQUEST:
		return s.clear(g, m)
	case pb.MessageType_GET_USER_STATS_REQUEST:
		return s.stats(ctx, g, m)
	case pb.MessageType_UPDATE_USER_STAT_REQUEST:
		return s.updateStat(g, m)
	}
	return nil, nil // no reply is an answer
}

func (s *Service) authInfo(ctx context.Context, c *Conn, m Message) (*Message, error) {
	var req pb.AuthInfoRequest
	if err := proto.Unmarshal(m.Payload, &req); err != nil {
		return nil, fmt.Errorf("galaxy: %w", err)
	}
	u, err := s.signedIn(ctx)
	if err != nil {
		return nil, err
	}
	resp := &pb.AuthInfoResponse{
		EnvironmentType: pb.EnvironmentType_ENVIRONMENT_PRODUCTION.Enum(),
		Region:          pb.Region_REGION_WORLD_WIDE.Enum(),
		UserId:          proto.Uint64(userIDKind | u.galaxyID),
		UserName:        proto.String(u.name),
	}
	client := auth.Client{ID: req.GetClientId(), Secret: req.GetClientSecret()}
	token, err := s.Auth.TokenForClient(ctx, client, req.GetOpenid())
	var refused *auth.Error
	switch {
	case err == nil:
		resp.RefreshToken = proto.String(token.RefreshToken)
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.As(err, &refused) && refused.StatusCode == http.StatusForbidden:
		// The account does not own the game. Closing the connection stops the SDK asking, as with
		// Comet.
		return nil, fmt.Errorf(
			"%w: GOG refused a token for client %s; the account does not own it",
			ErrRefused,
			client.ID,
		)
	default:
		// Offline, or GOG is having trouble: without a token, the game carries on and uses its
		// ledger.
		s.Log.Info("no token for the game", "conn", c.ID, "client", client.ID, "err", err)
	}

	g := s.game(client.ID, u.galaxyID)
	g.mu.Lock()
	g.client, g.openID = client, req.GetOpenid()
	if g.ledger == nil {
		g.ledger = loadLedger(s.LedgerRoot, u.galaxyID, g.clientID)
	}
	// A new session: what GOG holds may have changed, so fetch each list again.
	g.achievementsFetched, g.statsFetched = false, false
	if err == nil {
		g.token, g.exchangeFailed = token, time.Time{}
	}
	pending := g.ledger.pending()
	g.mu.Unlock()

	s.mu.Lock()
	_, known := s.conns[c]
	s.conns[c] = g
	s.mu.Unlock()
	if !known {
		// What follows belongs to the connection's lifetime, not this request's.
		context.AfterFunc(c.Context(), func() {
			s.mu.Lock()
			g := s.conns[c]
			delete(s.conns, c)
			s.mu.Unlock()
			s.scheduleSync(g)
		})
	}
	if err == nil && pending {
		s.scheduleSync(g)
	}

	// Goggles has no overlay, but SDKs are known to work after being told it is up, as Comet does.
	overlay, err := message(
		pb.MessageType_OVERLAY_STATE_CHANGE_NOTIFICATION,
		&pb.OverlayStateChangeNotification{
			OverlayState: pb.OverlayStateChangeNotification_OVERLAY_STATE_INITIALIZED.Enum(),
		},
	)
	if err != nil {
		return nil, err
	}
	if err := c.Send(*overlay); err != nil {
		return nil, err
	}
	s.Log.Info("-> "+overlay.String(), "conn", c.ID)
	return message(pb.MessageType_AUTH_INFO_RESPONSE, resp)
}

func (s *Service) achievements(ctx context.Context, g *game, m Message) (*Message, error) {
	var req pb.GetUserAchievementsRequest
	if err := proto.Unmarshal(m.Payload, &req); err != nil {
		return nil, fmt.Errorf("galaxy: %w", err)
	}
	if !g.isUser(req.UserId) {
		return nil, nil // no reply is an answer
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.achievementsFetched {
		if token := s.token(ctx, g); token != "" {
			online, err := s.Gameplay.Achievements(ctx, g.clientID, g.userID, token)
			switch {
			case err == nil:
				g.ledger.replaceAchievements(online)
				g.achievementsFetched = true
				s.save(g)
			case ctx.Err() != nil:
				return nil, ctx.Err()
			default:
				s.Log.Info(
					"answering achievements from the ledger",
					"client",
					g.clientID,
					"err",
					err,
				)
			}
		}
	}
	if !g.ledger.hasAchievements {
		// Nothing from GOG and nothing on disk: an empty list would tell the game there are none.
		return nil, nil // no reply is an answer
	}
	resp := &pb.GetUserAchievementsResponse{
		AchievementsMode: proto.String(g.ledger.mode),
		Language:         proto.String(language),
	}
	for _, a := range g.ledger.achievements {
		resp.UserAchievements = append(resp.UserAchievements, achievementProto(a))
	}
	return message(pb.MessageType_GET_USER_ACHIEVEMENTS_RESPONSE, resp)
}

func (s *Service) unlock(g *game, m Message) (*Message, error) {
	var req pb.UnlockUserAchievementRequest
	if err := proto.Unmarshal(m.Payload, &req); err != nil {
		return nil, fmt.Errorf("galaxy: %w", err)
	}
	at := time.Now().UTC()
	if t := req.GetTime(); t != 0 {
		at = time.Unix(int64(t), 0).UTC()
	}
	if s.change(g, func(l *ledger) bool { return l.unlock(req.GetAchievementId(), at) }) {
		s.Log.Info(
			"achievement unlocked",
			"client",
			g.clientID,
			"achievement",
			req.GetAchievementId(),
		)
		s.scheduleSync(g)
	}
	return message(pb.MessageType_UNLOCK_USER_ACHIEVEMENT_RESPONSE, nil)
}

func (s *Service) clear(g *game, m Message) (*Message, error) {
	var req pb.ClearUserAchievementRequest
	if err := proto.Unmarshal(m.Payload, &req); err != nil {
		return nil, fmt.Errorf("galaxy: %w", err)
	}
	if s.change(g, func(l *ledger) bool { return l.clear(req.GetAchievementId()) }) {
		s.Log.Info(
			"achievement cleared",
			"client",
			g.clientID,
			"achievement",
			req.GetAchievementId(),
		)
		s.scheduleSync(g)
	}
	return message(pb.MessageType_CLEAR_USER_ACHIEVEMENT_RESPONSE, nil)
}

func (s *Service) stats(ctx context.Context, g *game, m Message) (*Message, error) {
	var req pb.GetUserStatsRequest
	if err := proto.Unmarshal(m.Payload, &req); err != nil {
		return nil, fmt.Errorf("galaxy: %w", err)
	}
	if !g.isUser(req.UserId) {
		return nil, nil // no reply is an answer
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.statsFetched {
		if token := s.token(ctx, g); token != "" {
			online, err := s.Gameplay.Stats(ctx, g.clientID, g.userID, token)
			switch {
			case err == nil:
				g.ledger.replaceStats(online)
				g.statsFetched = true
				s.save(g)
			case ctx.Err() != nil:
				return nil, ctx.Err()
			default:
				s.Log.Info("answering stats from the ledger", "client", g.clientID, "err", err)
			}
		}
	}
	if !g.ledger.hasStats {
		return nil, nil // no reply is an answer
	}
	resp := &pb.GetUserStatsResponse{}
	for _, st := range g.ledger.stats {
		resp.UserStats = append(resp.UserStats, statProto(st))
	}
	return message(pb.MessageType_GET_USER_STATS_RESPONSE, resp)
}

func (s *Service) updateStat(g *game, m Message) (*Message, error) {
	var req pb.UpdateUserStatRequest
	if err := proto.Unmarshal(m.Payload, &req); err != nil {
		return nil, fmt.Errorf("galaxy: %w", err)
	}
	var (
		t     gameplay.StatType
		value = float64(req.GetFloatValue())
		known = true
	)
	switch req.GetValueType() {
	case pb.ValueType_VALUE_TYPE_INT:
		t, value = gameplay.StatInt, float64(req.GetIntValue())
	case pb.ValueType_VALUE_TYPE_FLOAT:
		t = gameplay.StatFloat
	case pb.ValueType_VALUE_TYPE_AVGRATE:
		t = gameplay.StatAverageRate
	default:
		known = false
	}
	if known {
		s.change(g, func(l *ledger) bool { return l.updateStat(req.GetStatId(), t, value) })
	}
	return message(pb.MessageType_UPDATE_USER_STAT_RESPONSE, nil)
}

// change applies f to g's ledger, and saves it if f reports a change.
func (s *Service) change(g *game, f func(*ledger) bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !f(g.ledger) {
		return false
	}
	s.save(g)
	return true
}

// save writes g's ledger; call holding g.mu.
func (s *Service) save(g *game) {
	if err := g.ledger.save(); err != nil {
		s.Log.Warn("could not save the ledger", "client", g.clientID, "err", err)
	}
}

// WaitForSyncs waits until the changes being sent to GOG have been, or ctx is done.
func (s *Service) WaitForSyncs(ctx context.Context) error {
	s.init()
	s.syncMu.Lock()
	idle := s.syncsIdle
	s.syncMu.Unlock()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close waits briefly for changes being sent to GOG. Close the Server first, so no new ones start.
func (s *Service) Close() error {
	s.init()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if s.WaitForSyncs(ctx) != nil {
		s.cancel()
		_ = s.WaitForSyncs(context.Background())
	}
	s.cancel()
	return nil
}

// scheduleSync sends g's pending changes to GOG. If a sync is running, it goes round once more.
func (s *Service) scheduleSync(g *game) {
	if g == nil {
		return
	}
	g.syncMu.Lock()
	if g.syncRunning {
		g.syncAgain = true
		g.syncMu.Unlock()
		return
	}
	g.syncRunning = true
	g.syncMu.Unlock()

	s.syncMu.Lock()
	if s.syncing == 0 {
		s.syncsIdle = make(chan struct{})
	}
	s.syncing++
	s.syncMu.Unlock()

	go func() {
		defer func() {
			s.syncMu.Lock()
			if s.syncing--; s.syncing == 0 {
				close(s.syncsIdle)
			}
			s.syncMu.Unlock()
		}()
		for {
			if err := s.sync(g); err != nil && s.stop.Err() == nil {
				s.Log.Info(
					"GOG did not take the changes; keeping them for later",
					"client",
					g.clientID,
					"err",
					err,
				)
			}
			g.syncMu.Lock()
			if !g.syncAgain || s.stop.Err() != nil {
				g.syncRunning, g.syncAgain = false, false
				g.syncMu.Unlock()
				return
			}
			g.syncAgain = false
			g.syncMu.Unlock()
		}
	}()
}

// sync sends g's pending changes, stopping at the first failure worth retrying.
func (s *Service) sync(g *game) error {
	ctx := s.stop
	g.mu.Lock()
	if g.ledger == nil || !g.ledger.pending() {
		g.mu.Unlock()
		return nil
	}
	achievements, stats := g.ledger.changes()
	token := s.token(ctx, g)
	g.mu.Unlock()
	if token == "" {
		return nil
	}

	var (
		sentAchievements []gameplay.GalaxyAchievement
		sentStats        []gameplay.Stat
		err              error
	)
	for _, a := range achievements {
		var sent bool
		if sent, err = s.send(
			g,
			s.Gameplay.SetAchievement(ctx, g.clientID, g.userID, a.ID, a.UnlockedAt, token),
		); err != nil {
			break
		}
		if sent {
			sentAchievements = append(sentAchievements, a)
		}
	}
	for _, st := range stats {
		if err != nil {
			break
		}
		var sent bool
		if sent, err = s.send(
			g,
			s.Gameplay.UpdateStat(ctx, g.clientID, g.userID, st, token),
		); sent {
			sentStats = append(sentStats, st)
		}
	}
	if len(sentAchievements) > 0 || len(sentStats) > 0 {
		g.mu.Lock()
		g.ledger.markSent(sentAchievements, sentStats)
		s.save(g)
		g.mu.Unlock()
		s.Log.Info("sent changes to GOG", "client", g.clientID,
			"achievements", len(sentAchievements), "stats", len(sentStats))
	}
	return err
}

// send reports whether a change is done with, and an error that should end the sync. One GOG
// refuses for good is done with; a transient failure or rejected token keeps it pending.
func (s *Service) send(g *game, err error) (bool, error) {
	var status *gog.StatusError
	switch {
	case err == nil:
		return true, nil
	case !errors.As(err, &status):
		return false, err
	case status.StatusCode == http.StatusUnauthorized:
		g.mu.Lock()
		g.token = auth.Tokens{}
		g.mu.Unlock()
		return false, err
	case status.StatusCode >= 400 && status.StatusCode < 500 &&
		status.StatusCode != http.StatusRequestTimeout && status.StatusCode != http.StatusTooManyRequests:
		s.Log.Warn("GOG refused a change; dropping it", "client", g.clientID, "err", err)
		return true, nil
	}
	return false, err
}

// token returns g's access token, renewed when close to expiry, or "" offline. Call holding g.mu.
func (s *Service) token(ctx context.Context, g *game) string {
	now := time.Now()
	if g.token.AccessToken != "" && !g.token.Expired(now, tokenSkew) {
		return g.token.AccessToken
	}
	if g.client.Secret == "" ||
		!g.exchangeFailed.IsZero() && now.Sub(g.exchangeFailed) < exchangeRetry {
		return ""
	}
	t, err := s.Auth.TokenForClient(ctx, g.client, g.openID)
	if err != nil {
		g.token = auth.Tokens{}
		if ctx.Err() == nil {
			g.exchangeFailed = now
			s.Log.Info("could not renew the game's token", "client", g.clientID, "err", err)
		}
		return ""
	}
	g.token, g.exchangeFailed = t, time.Time{}
	return t.AccessToken
}

// isUser reports whether a request is about the signed-in user, rather than a friend.
func (g *game) isUser(requested *uint64) bool {
	return requested == nil || *requested == 0 || *requested == userIDKind|g.userID
}

func (s *Service) game(clientID string, userID uint64) *game {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.games[clientID]
	if g == nil {
		g = &game{clientID: clientID, userID: userID}
		s.games[clientID] = g
	}
	return g
}

// signedIn returns who is signed in, fetched once; a failed fetch is retried next time.
func (s *Service) signedIn(ctx context.Context) (user, error) {
	s.userMu.Lock()
	defer s.userMu.Unlock()
	if s.user != nil {
		return *s.user, nil
	}
	data, err := s.Account.UserData(ctx)
	if err != nil {
		return user{}, fmt.Errorf("galaxy: %w", err)
	}
	id, err := strconv.ParseUint(data.GalaxyUserID, 10, 64)
	if err != nil {
		return user{}, errors.New("galaxy: userData.json carried no usable galaxyUserId")
	}
	s.user = &user{galaxyID: id, name: data.Username}
	return *s.user, nil
}

// message returns a reply of type t carrying body, which may be nil.
func message(t pb.MessageType, body proto.Message) (*Message, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = proto.Marshal(body); err != nil {
			return nil, fmt.Errorf("galaxy: %w", err)
		}
	}
	typ := uint32(t) // the protocol's own numbers, all small and positive
	return &Message{Sort: SortCommunication, Type: typ, Payload: payload}, nil
}

func achievementProto(
	a gameplay.GalaxyAchievement,
) *pb.GetUserAchievementsResponse_UserAchievement {
	p := &pb.GetUserAchievementsResponse_UserAchievement{
		AchievementId:          proto.Uint64(a.ID),
		Key:                    proto.String(a.Key),
		Name:                   proto.String(a.Name),
		Description:            proto.String(a.Description),
		ImageUrlLocked:         proto.String(a.ImageURLLocked),
		ImageUrlUnlocked:       proto.String(a.ImageURLUnlocked),
		VisibleWhileLocked:     proto.Bool(a.VisibleWhileLocked),
		Rarity:                 proto.Float32(a.Rarity),
		RarityLevelDescription: proto.String(a.RarityLevelDescription),
		RarityLevelSlug:        proto.String(a.RarityLevelSlug),
	}
	if !a.UnlockedAt.IsZero() {
		seconds := uint32(a.UnlockedAt.Unix()) // the protocol's fixed32 seconds
		p.UnlockTime = &seconds
	}
	return p
}

func statProto(st gameplay.Stat) *pb.GetUserStatsResponse_UserStat {
	p := &pb.GetUserStatsResponse_UserStat{
		StatId:        proto.Uint64(st.ID),
		Key:           proto.String(st.Key),
		IncrementOnly: proto.Bool(st.IncrementOnly),
		WindowSize:    st.Window,
	}
	if st.Type == gameplay.StatInt {
		p.ValueType = pb.ValueType_VALUE_TYPE_INT.Enum()
		p.IntValue = proto.Int32(int32(st.Value))
		p.IntDefaultValue = int32Of(st.DefaultValue)
		p.IntMinValue = int32Of(st.MinValue)
		p.IntMaxValue = int32Of(st.MaxValue)
		p.IntMaxChange = int32Of(st.MaxChange)
		return p
	}
	p.ValueType = pb.ValueType_VALUE_TYPE_FLOAT.Enum()
	if st.Type == gameplay.StatAverageRate {
		p.ValueType = pb.ValueType_VALUE_TYPE_AVGRATE.Enum()
	}
	p.FloatValue = proto.Float32(float32(st.Value))
	p.FloatDefaultValue = float32Of(st.DefaultValue)
	p.FloatMinValue = float32Of(st.MinValue)
	p.FloatMaxValue = float32Of(st.MaxValue)
	p.FloatMaxChange = float32Of(st.MaxChange)
	return p
}

func int32Of(v *float64) *int32 {
	if v == nil {
		return nil
	}
	return proto.Int32(int32(*v))
}

func float32Of(v *float64) *float32 {
	if v == nil {
		return nil
	}
	return proto.Float32(float32(*v))
}
