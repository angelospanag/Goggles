package remoteconfig

import (
	"testing"

	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

// coma2 is The Coma 2, captured 2026-12-05: cloud saves on Windows only.
const coma2 = `{"version":"1.2.37","content":{
  "MacOS":{"overlay":{"supported":true},"cloudStorage":{"enabled":false,"locations":[]}},
  "Windows":{"overlay":{"supported":true},"cloudStorage":{"enabled":true,"locations":[
    {"name":"saves","location":"<?APPLICATION_DATA_LOCAL_LOW?>/DevespressoGames/TheComa2ViciousSisters"}]}},
  "cloudStorage":{"quota":209715200}},"bases":[]}`

func TestSettingsForThePlatformAskedFor(t *testing.T) {
	tr := gogtest.Answer(200, coma2)
	windows, err := New(tr.Client()).CloudSaves(t.Context(), "52967903085470967", "windows")
	if err != nil {
		t.Fatal(err)
	}
	want := Location{
		Name:     "saves",
		Template: "<?APPLICATION_DATA_LOCAL_LOW?>/DevespressoGames/TheComa2ViciousSisters",
	}
	if !windows.Enabled || len(windows.Locations) != 1 || windows.Locations[0] != want ||
		windows.Quota != 209715200 {
		t.Errorf("windows %+v", windows)
	}
	if tr.URLs()[0] != "https://remote-config.gog.com/components/galaxy_client/clients/52967903085470967?component_version=2.0.45" {
		t.Errorf("url %s", tr.URLs()[0])
	}
	if tr.Authorizations()[0] != "" {
		t.Errorf("sent a token: %q", tr.Authorizations()[0])
	}
}

func TestAPlatformWithCloudSavesOffOrUnmentionedIsDisabled(t *testing.T) {
	for _, os := range []string{"osx", "linux"} {
		saves, err := New(
			gogtest.Answer(200, coma2).Client(),
		).CloudSaves(t.Context(), "52967903085470967", os)
		if err != nil || saves.Enabled || len(saves.Locations) != 0 {
			t.Errorf("%s: %+v, %v", os, saves, err)
		}
	}
}
