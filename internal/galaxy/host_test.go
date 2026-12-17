package galaxy

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/galaxy/pb"
	"github.com/angelospanag/goggles/internal/gog/account"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

func newHost(t *testing.T, addr, logPath string) *Host {
	t.Helper()
	c := gogtest.Answer(http.StatusNotFound, "{}").Client()
	h := &Host{
		Auth: auth.NewService(
			c,
			auth.NewMemoryStore(nil),
		),
		Account:    account.New(c),
		Gameplay:   gameplay.NewGalaxy(c),
		LedgerRoot: t.TempDir(),
		LogPath:    logPath,
		Addr:       addr,
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func TestStartingTwiceKeepsTheOneService(t *testing.T) {
	h := newHost(t, "127.0.0.1:0", "")
	if h.Start() != Running {
		t.Fatal("not running")
	}
	addr := h.ListenAddr()
	if h.Start() != Running || h.ListenAddr().String() != addr.String() {
		t.Error("started another")
	}
}

func TestAPortSomeoneElseHoldsIsReportedRatherThanFailing(t *testing.T) {
	galaxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = galaxy.Close() }()
	h := newHost(t, galaxy.Addr().String(), "")
	if s := h.Start(); s != PortInUse || h.ListenAddr() != nil {
		t.Errorf("%v %v", s, h.ListenAddr())
	}
}

func TestAStoppedServiceClosesItsPortAndCanStartAgain(t *testing.T) {
	h := newHost(t, "127.0.0.1:0", "")
	h.Start()
	addr := h.ListenAddr()
	h.Stop()
	if h.State() != Stopped {
		t.Error(h.State())
	}
	if nc, err := net.Dial("tcp", addr.String()); err == nil {
		_ = nc.Close()
		t.Error("still listening")
	}
	if h.Start() != Running {
		t.Error("did not start again")
	}
}

func TestTheLogRecordsWhereItListensAndWhatGamesSend(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "logs", "galaxy.log")
	h := newHost(t, "127.0.0.1:0", logPath)
	h.Start()
	game := connect(t, h.ListenAddr())
	// GET_LEADERBOARDS_REQUEST: unanswered, and needs no sign-in to log.
	game.send(
		Message{
			Sort: SortCommunication,
			Type: uint32(pb.MessageType_GET_LEADERBOARDS_REQUEST),
			Seq:  new(uint32(1)),
		},
	)
	deadline := time.Now().Add(5 * time.Second)
	var log string
	for time.Now().Before(deadline) && !strings.Contains(log, "(no answer)") {
		data, _ := os.ReadFile(logPath)
		log = string(data)
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"listening", "addr=127.0.0.1:", "<- GET_LEADERBOARDS_REQUEST", "(no answer)"} {
		if !strings.Contains(log, want) {
			t.Errorf("no %q in\n%s", want, log)
		}
	}
}

func TestTheLogRecordsTheOverlayPush(t *testing.T) {
	gog := newFakeGOG(t, http.StatusOK, http.StatusOK, "")
	logPath := filepath.Join(t.TempDir(), "galaxy.log")
	h := newHost(t, "127.0.0.1:0", logPath)
	c := gog.http.Client()
	h.Auth, h.Account, h.Gameplay = gog.auth, account.New(c), gameplay.NewGalaxy(c)
	h.Start()
	signIn(t, h.ListenAddr())
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "-> OVERLAY_STATE_CHANGE_NOTIFICATION") {
		t.Errorf("no overlay push in\n%s", data)
	}
}
