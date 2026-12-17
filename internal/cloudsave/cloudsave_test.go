package cloudsave

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/cloudstorage"
	"github.com/angelospanag/goggles/internal/gog/cloudstorage/cloudstoragetest"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
	"github.com/angelospanag/goggles/internal/gog/remoteconfig"
	"github.com/angelospanag/goggles/internal/launch"
)

const (
	clientID = "52472569771423029"
	userID   = "48485266454929432"
	name     = "saves/SaveGame.dat"
)

var then = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

const remoteConfigJSON = `{"version":"1.2.37","content":{
  "MacOS":{"cloudStorage":{"enabled":true,"locations":[
    {"name":"saves","location":"<?APPLICATION_SUPPORT?>/Studio/Game/GOG_cloud"}]}},
  "Windows":{"cloudStorage":{"enabled":true,"locations":[
    {"name":"saves","location":"<?APPLICATION_DATA_LOCAL_LOW?>/Studio/Game"}]}},
  "Linux":{"cloudStorage":{"enabled":false,"locations":[]}},
  "cloudStorage":{"quota":209715200}},"bases":[]}`

func loc(n, template string) remoteconfig.Location {
	return remoteconfig.Location{Name: n, Template: template}
}

func TestResolvingLocations(t *testing.T) {
	mac := MacLocations("/Games/absolutedrift.app", "/Users/me")
	tests := []struct {
		name string
		l    Locations
		tmpl string
		want string
	}{
		{
			"application support on macOS",
			mac,
			"<?APPLICATION_SUPPORT?>/unity.Funselektor Labs Inc..Absolute Drift/GOG_cloud",
			filepath.Join(
				"/Users/me",
				"Library",
				"Application Support",
				"unity.Funselektor Labs Inc..Absolute Drift",
				"GOG_cloud",
			),
		},
		{
			"local low in the profile given",
			WindowsLocations("/Games/Coma2", "/bottle/drive_c/users/crossover"),
			"<?APPLICATION_DATA_LOCAL_LOW?>/DevespressoGames/TheComa2ViciousSisters",
			filepath.Join(
				"/bottle/drive_c/users/crossover",
				"AppData",
				"LocalLow",
				"DevespressoGames",
				"TheComa2ViciousSisters",
			),
		},
		{
			"backslashes separate folders too",
			mac,
			`<?INSTALL?>\Saves\Slot1`,
			filepath.Join("/Games/absolutedrift.app", "Saves", "Slot1"),
		},
		// Unknown here, or GOG's input climbing out of its folder.
		{"Windows placeholder on macOS", mac, "<?APPLICATION_DATA_LOCAL_LOW?>/Studio/Game", ""},
		{"unknown placeholder", mac, "<?SOMETHING_NEW?>/Studio/Game", ""},
		{"no placeholder", mac, "/absolute/path", ""},
		{"climbing out", mac, "<?APPLICATION_SUPPORT?>/../../.ssh", ""},
	}
	for _, tt := range tests {
		f, ok := tt.l.Resolve(loc("saves", tt.tmpl))
		if ok != (tt.want != "") || f.Dir != tt.want || ok && f.Name != "saves" {
			t.Errorf("%s: %+v, %v", tt.name, f, ok)
		}
	}
}

func TestAWindowsBuildUnderCrossOverKeepsItsSavesInTheBottle(t *testing.T) {
	l, ok := BuildLocations(
		"windows",
		"/Games/Coma2",
		launch.CrossOver{App: "/CrossOver.app", Bottle: "Games", BottlePath: "/Bottles/Games"},
	)
	f, resolved := l.Resolve(
		loc("saves", "<?APPLICATION_DATA_LOCAL_LOW?>/DevespressoGames/TheComa2ViciousSisters"),
	)
	want := filepath.Join(
		"/Bottles/Games",
		"drive_c",
		"users",
		"crossover",
		"AppData",
		"LocalLow",
		"DevespressoGames",
		"TheComa2ViciousSisters",
	)
	if !ok || !resolved || f.Dir != want {
		t.Errorf("%+v, %v %v", f, ok, resolved)
	}
	// A runner whose prefix is unknown cannot place saves.
	if _, ok := BuildLocations(
		"windows",
		"/Games/Coma2",
		launch.CrossOver{App: "/CrossOver.app", Bottle: "Games"},
	); ok {
		t.Error("resolved without a prefix")
	}
	// Each bottle is its own scope, and a native build has none.
	a := WindowsLocations("/Games/x", "/Bottles/Games/drive_c/users/crossover")
	b := WindowsLocations("/Games/x", "/Bottles/Steam/drive_c/users/crossover")
	if a.Scope == b.Scope || MacLocations("/Games/x.app", "/Users/me").Scope != "" {
		t.Error("scopes wrong")
	}
}

func TestPlan(t *testing.T) {
	recorded := synced{CloudHash: "cloud-hash", Size: 2054, Modified: then}
	local := func(size, later int64) *localFile {
		return &localFile{
			Name:     name,
			Path:     "/saves/SaveGame.dat",
			Size:     size,
			Modified: then.Add(time.Duration(later)),
		}
	}
	cloud := func(hash string) *cloudstorage.File { return &cloudstorage.File{Name: name, Hash: hash, Bytes: 385} }
	tests := []struct {
		name   string
		local  *localFile
		cloud  *cloudstorage.File
		record *synced
		want   action
	}{
		{"only on disk", local(2054, 0), nil, nil, upload},
		{"only in the cloud", nil, cloud("cloud-hash"), nil, download},
		{"both sides, no record", local(2054, 0), cloud("cloud-hash"), nil, conflict},
		{"neither changed", local(2054, 0), cloud("cloud-hash"), &recorded, 0},
		{"newer here", local(2054, 100), cloud("cloud-hash"), &recorded, upload},
		{"another size at the same time", local(9, 0), cloud("cloud-hash"), &recorded, upload},
		{"new hash in the cloud", local(2054, 0), cloud("newer"), &recorded, download},
		{"both changed", local(2054, 100), cloud("newer"), &recorded, conflict},
		// Nothing is deleted: a file missing on one side comes back from the other.
		{"deleted from the cloud", local(2054, 0), nil, &recorded, upload},
		{"deleted here", nil, cloud("cloud-hash"), &recorded, download},
	}
	for _, tt := range tests {
		var (
			l []localFile
			c []cloudstorage.File
		)
		r := map[string]synced{}
		if tt.local != nil {
			l = append(l, *tt.local)
		}
		if tt.cloud != nil {
			c = append(c, *tt.cloud)
		}
		if tt.record != nil {
			r[name] = *tt.record
		}
		steps := plan(l, c, r)
		switch {
		case tt.want == 0 && len(steps) != 0:
			t.Errorf("%s: %v", tt.name, steps)
		case tt.want != 0 && (len(steps) != 1 || steps[0] != step{name, tt.want}):
			t.Errorf("%s: %v, want %v", tt.name, steps, tt.want)
		}
	}
}

// harness is a sync against fake remote-config, auth and cloud storage, with real files.
type harness struct {
	t      *testing.T
	home   string
	cloud  *cloudstoragetest.Storage
	syncer *Syncer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, home: t.TempDir(), cloud: &cloudstoragetest.Storage{}}
	cloudTransport := h.cloud.Transport()
	tr := &gogtest.Transport{Respond: func(req *http.Request, call int) *http.Response {
		switch req.URL.Host {
		case "remote-config.gog.com":
			return gogtest.JSON(200, remoteConfigJSON)
		case "auth.gog.com":
			return gogtest.JSON(
				200,
				`{"access_token":"game-access","refresh_token":"game-refresh","expires_in":3600,"user_id":"`+userID+`"}`,
			)
		case "cloudstorage.gog.com":
			resp, _ := cloudTransport.RoundTrip(req)
			return resp
		}
		return gogtest.Text(404, "")
	}}
	store := auth.NewMemoryStore(
		&auth.Tokens{
			AccessToken:  "stored",
			RefreshToken: "stored-refresh",
			ExpiresAt:    time.Now().Add(time.Hour),
		},
	)
	h.syncer = &Syncer{
		Auth:         auth.NewService(tr.Client(), store),
		RemoteConfig: remoteconfig.New(tr.Client()),
		Storage:      cloudstorage.New(tr.Client()),
		Root:         t.TempDir(),
	}
	return h
}

func (h *harness) folder() string {
	return filepath.Join(h.home, "Library", "Application Support", "Studio", "Game", "GOG_cloud")
}

func (h *harness) savePath() string { return filepath.Join(h.folder(), "SaveGame.dat") }

func (h *harness) request(c Choice) Request {
	return Request{
		ClientID:     clientID,
		ClientSecret: "secret",
		OS:           "osx",
		Locations:    MacLocations("/Games/game.app", h.home),
		Conflicts:    c,
	}
}

func (h *harness) sync(c Choice) Result {
	h.t.Helper()
	r, err := h.syncer.Sync(h.t.Context(), h.request(c))
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func writeSave(t *testing.T, path, content string, modified time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
}

func readSave(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (h *harness) inCloud() string {
	return string(cloudstoragetest.Inflate(h.cloud.Objects()[name].Stored))
}

func TestALocalSaveReachesTheCloud(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "lap 1", then)
	r := h.sync(Ask)
	if !r.Enabled || !slices.Equal(r.Uploaded, []string{name}) || h.inCloud() != "lap 1" {
		t.Errorf("result %+v, cloud %q", r, h.inCloud())
	}
}

func TestACloudSaveIsWrittenWithItsOwnModificationTime(t *testing.T) {
	h := newHarness(t)
	h.cloud.Seed(name, []byte("from the other machine"), then)
	r := h.sync(Ask)
	if !slices.Equal(r.Downloaded, []string{name}) ||
		readSave(t, h.savePath()) != "from the other machine" {
		t.Fatalf("result %+v", r)
	}
	if info, err := os.Stat(h.savePath()); err != nil || !info.ModTime().Equal(then) {
		t.Errorf("modified %v, %v", info.ModTime(), err)
	}
	// Nothing was here to lose, so there is no "before"; the "after" holds the downloaded save.
	list, _ := h.syncer.Snapshots().List(userID, clientID, "")
	if r.Before != nil || len(list) != 1 || list[0].Reason != "After sync" {
		t.Errorf("before %+v, snapshots %+v", r.Before, list)
	}
}

func TestASecondSyncWithNothingChangedTransfersNothing(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "lap 1", then)
	h.sync(Ask)
	calls := len(h.cloud.Calls())
	snapshots, _ := h.syncer.Snapshots().List(userID, clientID, "")
	r := h.sync(Ask)
	if len(r.Uploaded)+len(r.Downloaded)+len(r.Conflicts) != 0 {
		t.Errorf("result %+v", r)
	}
	// One listing, and no snapshot.
	if got := h.cloud.Calls()[calls:]; len(got) != 1 ||
		got[0] != (cloudstoragetest.Call{Method: http.MethodGet}) {
		t.Errorf("calls %+v", got)
	}
	if again, _ := h.syncer.Snapshots().List(userID, clientID, ""); len(again) != len(snapshots) {
		t.Errorf("%d snapshots, then %d", len(snapshots), len(again))
	}
}

// The record must keep a file's time exactly, or a fine one would read as a change.
func TestAFineModificationTimeIsNoChange(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "lap 1", then.Add(123_456_789*time.Nanosecond))
	h.sync(Ask)
	if r := h.sync(Ask); len(r.Uploaded)+len(r.Downloaded)+len(r.Conflicts) != 0 {
		t.Errorf("nothing changed, yet %+v", r)
	}
	h.cloud.Seed(name, []byte("lap 2"), then.Add(24*time.Hour))
	if r := h.sync(Ask); !slices.Equal(r.Downloaded, []string{name}) || len(r.Conflicts) != 0 {
		t.Errorf("the cloud's newer save should come down without asking: %+v", r)
	}
}

// Without a record it can read, a sync asks rather than guess which side is newer.
func TestARecordInAnotherFormatIsIgnored(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "here", then)
	hash := h.cloud.Seed(name, []byte("there"), then)
	record := fmt.Sprintf(`{"version":1,"files":{%q:{"cloudHash":%q,"size":4}}}`, name, hash)
	path := filepath.Join(h.syncer.Root, userID, clientID+".json")
	writeSave(t, path, record, then)
	if r := h.sync(Ask); !slices.Equal(r.Conflicts, []string{name}) ||
		len(r.Uploaded)+len(r.Downloaded) != 0 || readSave(t, h.savePath()) != "here" {
		t.Errorf("result %+v", r)
	}
}

// Records and snapshots outlive the version that wrote them, so their shape must not drift.
func TestTheStoredShapeOfRecordsAndSnapshots(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "lap 1", then)
	h.sync(Ask)
	const want = `"2026-12-01T12:00:00Z"`

	data, err := os.ReadFile(filepath.Join(h.syncer.Root, userID, clientID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Version int `json:"version"`
		Files   map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	f := record.Files[name]
	hash := string(f["cloudHash"])
	if record.Version != 3 || len(f) != 3 || hash == "" || hash == "null" ||
		string(f["size"]) != "5" || string(f["modified"]) != want {
		t.Errorf("record %s", data)
	}

	list, _ := h.syncer.Snapshots().List(userID, clientID, "")
	dir, _ := h.syncer.Snapshots().Dir(userID, clientID, "")
	data, err = os.ReadFile(filepath.Join(dir, list[0].ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap struct{ Files []map[string]json.RawMessage }
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Files) != 1 || len(snap.Files[0]) != 4 ||
		string(snap.Files[0]["modified"]) != want {
		t.Errorf("snapshot %s", data)
	}
}

func TestPlayingAgainUploadsTheChangedSave(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "lap 1", then)
	h.sync(Ask)
	writeSave(t, h.savePath(), "lap 2", then.Add(24*time.Hour))
	if r := h.sync(Ask); !slices.Equal(r.Uploaded, []string{name}) || h.inCloud() != "lap 2" {
		t.Errorf("result %+v, cloud %q", r, h.inCloud())
	}
}

func TestTheSameSaveOnBothSidesAtTheFirstSyncIsNoConflict(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "same", then)
	h.cloud.Seed(name, []byte("same"), then)
	for range 2 {
		if r := h.sync(Ask); len(r.Uploaded)+len(r.Downloaded)+len(r.Conflicts) != 0 {
			t.Errorf("result %+v", r)
		}
	}
}

func TestConflicts(t *testing.T) {
	tests := []struct {
		choice         Choice
		local, inCloud string
	}{
		// Left alone and reported.
		{Ask, "mine", "theirs"},
		{KeepLocal, "mine", "mine"},
		{KeepCloud, "theirs", "theirs"},
	}
	for _, tt := range tests {
		h := newHarness(t)
		writeSave(t, h.savePath(), "mine", then)
		h.cloud.Seed(name, []byte("theirs"), then)
		r := h.sync(tt.choice)
		if readSave(t, h.savePath()) != tt.local || h.inCloud() != tt.inCloud {
			t.Errorf("%v: local %q, cloud %q", tt.choice, readSave(t, h.savePath()), h.inCloud())
		}
		if tt.choice == Ask && !slices.Equal(r.Conflicts, []string{name}) {
			t.Errorf("conflicts %v", r.Conflicts)
		}
	}
}

func TestKeepingTheCloudsCopyCanBeUndone(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "mine", then)
	h.cloud.Seed(name, []byte("theirs"), then)
	r := h.sync(KeepCloud)
	if r.Before == nil {
		t.Fatal("nothing to undo with")
	}
	n, err := h.syncer.Restore(t.Context(), h.request(Ask), userID, r.Before.ID)
	if err != nil || n != 1 || readSave(t, h.savePath()) != "mine" {
		t.Fatalf("restored %d, %v: %q", n, err, readSave(t, h.savePath()))
	}
	if info, _ := os.Stat(h.savePath()); !info.ModTime().Equal(then) {
		t.Errorf("modified %v", info.ModTime())
	}
}

func TestARestoredSaveGoesUpAtTheNextSync(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "lap 1", then)
	h.sync(Ask)
	writeSave(t, h.savePath(), "lap 2, ruined", then.Add(24*time.Hour))
	h.sync(Ask)
	list, _ := h.syncer.Snapshots().List(userID, clientID, "")
	i := slices.IndexFunc(list, func(s Snapshot) bool { return s.Size() == int64(len("lap 1")) })
	if i < 0 {
		t.Fatalf("no snapshot of lap 1 in %+v", list)
	}
	if _, err := h.syncer.Restore(t.Context(), h.request(Ask), userID, list[i].ID); err != nil {
		t.Fatal(err)
	}
	if r := h.sync(Ask); !slices.Equal(r.Uploaded, []string{name}) || h.inCloud() != "lap 1" {
		t.Errorf("result %+v, cloud %q", r, h.inCloud())
	}
}

func TestMovingAGameBetweenBottlesNeverSendsTheOldBottlesSaveOverANewerOne(t *testing.T) {
	h := newHarness(t)
	bottleA := filepath.Join(h.home, "A", "drive_c", "users", "crossover")
	bottleB := filepath.Join(h.home, "B", "drive_c", "users", "crossover")
	saveIn := func(profile string) string {
		return filepath.Join(profile, "AppData", "LocalLow", "Studio", "Game", "SaveGame.dat")
	}
	syncIn := func(profile string) Result {
		r, err := h.syncer.Sync(
			t.Context(),
			Request{
				ClientID:     clientID,
				ClientSecret: "secret",
				OS:           "windows",
				Locations:    WindowsLocations("/Games/game", profile),
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	writeSave(t, saveIn(bottleA), "v1", then)
	if r := syncIn(bottleA); !slices.Equal(r.Uploaded, []string{name}) {
		t.Fatalf("A: %+v", r)
	}
	// Moved to bottle B: the save comes down, the game saves again, and that goes up.
	if r := syncIn(bottleB); !slices.Equal(r.Downloaded, []string{name}) {
		t.Fatalf("B: %+v", r)
	}
	writeSave(t, saveIn(bottleB), "v2", then.Add(24*time.Hour))
	if r := syncIn(bottleB); !slices.Equal(r.Uploaded, []string{name}) {
		t.Fatalf("B again: %+v", r)
	}
	// Back in bottle A, whose save nobody touched: the newer one comes down instead.
	back := syncIn(bottleA)
	if len(back.Uploaded) != 0 || !slices.Equal(back.Downloaded, []string{name}) ||
		readSave(t, saveIn(bottleA)) != "v2" ||
		h.inCloud() != "v2" {
		t.Errorf("back in A: %+v", back)
	}
}

func TestAPlatformWithoutCloudSavesTouchesNothing(t *testing.T) {
	h := newHarness(t)
	r, err := h.syncer.Sync(
		t.Context(),
		Request{
			ClientID:     clientID,
			ClientSecret: "secret",
			OS:           "linux",
			Locations:    LinuxLocations("/Games/game"),
		},
	)
	if err != nil || r.Enabled || len(h.cloud.Calls()) != 0 {
		t.Errorf("result %+v, %v, calls %v", r, err, h.cloud.Calls())
	}
}

func TestACloudNameThatClimbsOutIsNeverWritten(t *testing.T) {
	h := newHarness(t)
	h.cloud.Seed("saves/../../escape.dat", []byte{1}, then)
	if _, err := h.syncer.Sync(t.Context(), h.request(Ask)); err == nil {
		t.Error("synced a name that climbs out")
	}
	if _, err := os.Stat(
		filepath.Join(h.home, "Library", "Application Support", "Studio", "escape.dat"),
	); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Errorf("escaped: %v", err)
	}
}

// A crash partway through a write leaves its temporary file among the saves.
func TestALeftoverTemporaryFileIsNotASave(t *testing.T) {
	h := newHarness(t)
	writeSave(t, h.savePath(), "lap 1", then)
	writeSave(t, h.savePath()+".goggles-tmp", "la", then)
	if r := h.sync(Ask); !slices.Equal(r.Uploaded, []string{name}) {
		t.Errorf("uploaded %v", r.Uploaded)
	}
	// Nor is one that already reached the cloud.
	h.cloud.Seed("saves/Other.dat.goggles-tmp", []byte("la"), then)
	if r := h.sync(Ask); len(r.Downloaded) != 0 {
		t.Errorf("downloaded %v", r.Downloaded)
	}
}

func TestAFailedWriteLeavesNoTemporaryFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SaveGame.dat")
	// A folder in the way makes the rename fail.
	if err := os.Mkdir(path, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomically(path, []byte("lap 1"), then); err == nil {
		t.Fatal("replaced a folder")
	}
	if _, err := os.Stat(path + ".goggles-tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("left behind: %v", err)
	}
}

func TestSaveFoldersNeedNoSignInOrCloud(t *testing.T) {
	h := newHarness(t)
	folders, err := h.syncer.Folders(
		t.Context(),
		clientID,
		"osx",
		MacLocations("/Games/game.app", h.home),
	)
	if err != nil || len(folders) != 1 || folders[0] != (Folder{"saves", h.folder()}) ||
		len(h.cloud.Calls()) != 0 {
		t.Errorf("folders %+v, %v", folders, err)
	}
}

// snapshotHarness writes saves in a folder and takes snapshots of it.
type snapshotHarness struct {
	t     *testing.T
	saves string
	s     Snapshots
}

func newSnapshots(t *testing.T) *snapshotHarness {
	return &snapshotHarness{t: t, saves: t.TempDir(), s: Snapshots{Root: t.TempDir()}}
}

func (h *snapshotHarness) folders() []Folder { return []Folder{{"saves", h.saves}} }

func (h *snapshotHarness) write(rel, content string) {
	writeSave(h.t, filepath.Join(h.saves, filepath.FromSlash(rel)), content, then)
}

func (h *snapshotHarness) take(keep int) (Snapshot, bool) {
	h.t.Helper()
	s, taken, err := h.s.Take(userID, clientID, "", h.folders(), "Before sync", keep)
	if err != nil {
		h.t.Fatal(err)
	}
	return s, taken
}

func (h *snapshotHarness) objects() int {
	dir, _ := h.s.Dir(userID, clientID, "")
	entries, _ := os.ReadDir(filepath.Join(dir, "objects"))
	return len(entries)
}

func (h *snapshotHarness) list() []Snapshot {
	list, err := h.s.List(userID, clientID, "")
	if err != nil {
		h.t.Fatal(err)
	}
	return list
}

func TestSnapshots(t *testing.T) {
	t.Run("lists every file by its cloud name", func(t *testing.T) {
		h := newSnapshots(t)
		h.write("slot1.sav", "one")
		h.write("profiles/me.cfg", "cfg")
		s, taken := h.take(10)
		if !taken || len(s.Files) != 2 || s.Files[0].Name != "saves/profiles/me.cfg" ||
			s.Files[1].Name != "saves/slot1.sav" ||
			s.Size() != 6 {
			t.Errorf("snapshot %+v", s)
		}
	})
	t.Run("nothing to keep takes none", func(t *testing.T) {
		h := newSnapshots(t)
		if _, taken := h.take(10); taken || len(h.list()) != 0 {
			t.Error("took one of nothing")
		}
	})
	t.Run("unchanged saves take no second one", func(t *testing.T) {
		h := newSnapshots(t)
		h.write("slot1.sav", "one")
		first, _ := h.take(10)
		if again, taken := h.take(10); taken || again.ID != first.ID || len(h.list()) != 1 {
			t.Error("took a duplicate")
		}
	})
	t.Run("unchanged files are stored once", func(t *testing.T) {
		h := newSnapshots(t)
		h.write("big.sav", string(make([]byte, 4096)))
		h.write("slot1.sav", "one")
		h.take(10)
		h.write("slot1.sav", "two")
		h.take(10)
		if h.objects() != 3 {
			t.Errorf("%d objects", h.objects())
		}
	})
	t.Run("only the newest are kept, with what they use", func(t *testing.T) {
		h := newSnapshots(t)
		for lap := range 5 {
			h.write("slot1.sav", "lap "+string(rune('1'+lap)))
			h.take(2)
		}
		list := h.list()
		if len(list) != 2 || list[0].ID <= list[1].ID || h.objects() != 2 {
			t.Errorf("%d kept, %d objects", len(list), h.objects())
		}
	})
	t.Run("restoring snapshots first and deletes nothing", func(t *testing.T) {
		h := newSnapshots(t)
		h.write("slot1.sav", "good")
		good, _ := h.take(10)
		h.write("slot1.sav", "ruined")
		h.write("slot2.sav", "new since")
		n, err := h.s.Restore(userID, clientID, "", good.ID, h.folders(), 10)
		if err != nil || n != 1 {
			t.Fatalf("restored %d, %v", n, err)
		}
		if readSave(t, filepath.Join(h.saves, "slot1.sav")) != "good" ||
			readSave(t, filepath.Join(h.saves, "slot2.sav")) != "new since" {
			t.Error("wrong files")
		}
		if undo := h.list()[0]; undo.Reason != "Before restore" || len(undo.Files) != 2 {
			t.Errorf("undo %+v", undo)
		}
	})
	t.Run("one read from disk restores with its files' times", func(t *testing.T) {
		h := newSnapshots(t)
		h.write("slot1.sav", "good")
		good, _ := h.take(10)
		f := good.Files[0]
		stored := fmt.Sprintf(
			`{"id":%q,"takenAt":"2026-12-01T12:00:00+00:00","reason":"Before sync",`+
				`"files":[{"name":%q,"size":%d,"sha256":%q,"modified":"2026-12-01T12:00:00Z"}]}`,
			good.ID,
			f.Name,
			f.Size,
			f.SHA256,
		)
		dir, _ := h.s.Dir(userID, clientID, "")
		if err := os.WriteFile(
			filepath.Join(dir, good.ID+".json"),
			[]byte(stored),
			0o600,
		); err != nil {
			t.Fatal(err)
		}
		h.write("slot1.sav", "ruined")
		if _, err := h.s.Restore(userID, clientID, "", good.ID, h.folders(), 10); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(h.saves, "slot1.sav"))
		if err != nil || !info.ModTime().Equal(then) {
			t.Errorf("restored with time %v, %v; want %v", info.ModTime(), err, then)
		}
	})
	t.Run("a snapshot whose contents are gone restores nothing", func(t *testing.T) {
		h := newSnapshots(t)
		h.write("slot1.sav", "good")
		good, _ := h.take(10)
		h.write("slot1.sav", "now")
		dir, _ := h.s.Dir(userID, clientID, "")
		if err := os.RemoveAll(filepath.Join(dir, "objects")); err != nil {
			t.Fatal(err)
		}
		if _, err := h.s.Restore(
			userID,
			clientID,
			"",
			good.ID,
			h.folders(),
			10,
		); !errors.Is(
			err,
			ErrNoSnapshot,
		) {
			t.Errorf("err %v", err)
		}
		if readSave(t, filepath.Join(h.saves, "slot1.sav")) != "now" {
			t.Error("changed the saves anyway")
		}
	})
	t.Run("each bottle keeps its own", func(t *testing.T) {
		h := newSnapshots(t)
		h.write("slot1.sav", "one")
		if _, _, err := h.s.Take(
			userID,
			clientID,
			"/bottles/a/drive_c/users/crossover",
			h.folders(),
			"Before sync",
			10,
		); err != nil {
			t.Fatal(err)
		}
		a, _ := h.s.List(userID, clientID, "/bottles/a/drive_c/users/crossover")
		b, _ := h.s.List(userID, clientID, "/bottles/b/drive_c/users/crossover")
		if len(a) != 1 || len(b) != 0 {
			t.Errorf("a %d, b %d", len(a), len(b))
		}
	})
	t.Run("ids that are not numbers are refused", func(t *testing.T) {
		if _, err := (Snapshots{Root: t.TempDir()}).Dir("../..", clientID, ""); err == nil {
			t.Error("accepted")
		}
	})
}
