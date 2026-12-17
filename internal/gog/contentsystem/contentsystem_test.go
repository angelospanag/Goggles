package contentsystem

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"crypto/rand"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

// buildsJSON is trimmed from a real content-system answer.
const buildsJSON = `{
  "total_count": 18, "count": 2, "has_private_branches": true,
  "items": [
    {"build_id": "56879739721465886", "product_id": "1136126792", "os": "windows", "branch": "beta",
     "version_name": "2b8ffa30", "tags": ["receiver_v2", "csb_10_6_1_w_141"], "public": true,
     "date_published": "2023-09-19T18:36:09+0000", "generation": 2,
     "link": "https://gog-cdn-fastly.gog.com/content-system/v2/meta/4f/eb/4feb48374c1b9d0113391e995b6e8454"},
    {"build_id": "56631974714622235", "product_id": "1136126792", "os": "windows", "branch": null,
     "version_name": "5f6049d", "tags": ["receiver_v1"], "public": true,
     "date_published": "2023-06-26T09:12:00+0000", "generation": 2,
     "link": "https://gog-cdn-fastly.gog.com/content-system/v2/meta/7a/15/7a15417223b2cc2328271e7bbcb65fc2"}
  ]
}`

func TestBuildsAsksForTheGeneration2List(t *testing.T) {
	tr := gogtest.Answer(200, buildsJSON)
	if _, err := New(tr.Client()).Builds(t.Context(), 1136126792, "osx"); err != nil {
		t.Fatal(err)
	}
	if want := "https://content-system.gog.com/products/1136126792/os/osx/builds?generation=2"; tr.URLs()[0] != want {
		t.Errorf("url %s", tr.URLs()[0])
	}
}

func TestBuildsReadsTheSnakeCaseList(t *testing.T) {
	list, err := New(
		gogtest.Answer(200, buildsJSON).Client(),
	).Builds(t.Context(), 1136126792, "windows")
	if err != nil {
		t.Fatal(err)
	}
	if list.TotalCount != 18 || !list.HasPrivateBranches {
		t.Errorf("list %+v", list)
	}
	beta := list.Items[0]
	if beta.BuildID != "56879739721465886" || beta.BranchName() != "beta" || beta.Generation != 2 ||
		!slices.Equal(beta.Tags, []string{"receiver_v2", "csb_10_6_1_w_141"}) ||
		beta.Link != "https://gog-cdn-fastly.gog.com/content-system/v2/meta/4f/eb/4feb48374c1b9d0113391e995b6e8454" {
		t.Errorf("beta %+v", beta)
	}
	// Newest first spans branches: the first item is not the current release.
	if list.Items[1].Branch != nil || list.Items[1].BuildID != "56631974714622235" {
		t.Errorf("default %+v", list.Items[1])
	}
}

func TestTimestampsWithOrWithoutAColon(t *testing.T) {
	for _, tc := range []struct{ published, want string }{
		{"2023-09-19T18:36:09+0000", "2023-09-19T18:36:09+00:00"},
		{"2023-09-19T18:36:09+0200", "2023-09-19T18:36:09+02:00"},
		{"2023-09-19T18:36:09-0500", "2023-09-19T18:36:09-05:00"},
		{"2023-09-19T18:36:09+02:00", "2023-09-19T18:36:09+02:00"},
		{"2023-09-19T18:36:09Z", "2023-09-19T18:36:09+00:00"},
	} {
		got := publishedAt(t, `"`+tc.published+`"`)
		want, _ := time.Parse(time.RFC3339, tc.want)
		if !got.Equal(want) {
			t.Errorf("%s: got %v", tc.published, got)
		}
	}
	for _, unreadable := range []string{"null", `""`, `"not a date at all"`} {
		if got := publishedAt(t, unreadable); !got.IsZero() {
			t.Errorf("%s: got %v", unreadable, got)
		}
	}
}

func publishedAt(t *testing.T, published string) time.Time {
	t.Helper()
	tr := gogtest.Answer(200, `{"items":[{"build_id":"1","date_published":`+published+`}]}`)
	list, err := New(tr.Client()).Builds(t.Context(), 1, "windows")
	if err != nil {
		t.Fatal(err)
	}
	return list.Items[0].DatePublished.Time
}

func TestANumericTimestampIsAnError(t *testing.T) {
	tr := gogtest.Answer(200, `{"items":[{"build_id":"1","date_published":12345}]}`)
	if _, err := New(tr.Client()).Builds(t.Context(), 1, "windows"); err == nil {
		t.Error("read a number as a time")
	}
}

func TestAGeneration1EntryWithANumericLegacyBuildID(t *testing.T) {
	// From Empire Earth Gold Edition's list (2026-12-06), where it used to fail the whole list.
	tr := gogtest.Answer(200, `{"total_count": 1, "count": 1, "items": [{
	  "build_id": "1581", "product_id": "1207658777", "os": "windows", "branch": null,
	  "version_name": "", "tags": [], "public": true, "date_published": "2015-01-08T19:38:03+0000",
	  "generation": 1, "legacy_build_id": 27117483,
	  "link": "https://gog-cdn-fastly.gog.com/content-system/v1/manifests/1207658777/windows/27117483/repository.json"}]}`)
	list, err := New(tr.Client()).Builds(t.Context(), 1207658777, "windows")
	if err != nil || list.Items[0].LegacyBuildID.String() != "27117483" {
		t.Errorf("list %+v, %v", list, err)
	}
}

func TestAnUnreadableListIsAnError(t *testing.T) {
	if _, err := New(
		gogtest.Answer(200, `{"items": [{"generation": "two"}]}`).Client(),
	).Builds(t.Context(), 1, "windows"); err == nil {
		t.Error("read an unreadable list")
	}
}

func TestAFailedRequestCarriesTheStatus(t *testing.T) {
	_, err := New(
		gogtest.Answer(http.StatusNotFound, "nope").Client(),
	).Builds(t.Context(), 1, "windows")
	if !gog.IsStatus(err, http.StatusNotFound) {
		t.Errorf("err %v", err)
	}
}

const chunkHash = "12c3cf8103ef7d265a5cb50688f86ee7"

// secureLinkJSON is a live answer, its tokens replaced. Its endpoints place {path} differently.
const secureLinkJSON = `{
  "product_id": 1136126792, "type": "depot",
  "urls": [
    {"endpoint_name": "fastly",
     "url_format": "{base_url}/token=nva={expires_at}~dirs={dirs}~token={token}{path}",
     "parameters": {"base_url": "https://gog-cdn-fastly.gog.com", "path": "/content-system/v2/store/1136126792",
                    "token": "0000token0000", "expires_at": 1786579399, "dirs": 4},
     "priority": 10, "max_fails": 100, "supports_generation": [1, 2], "fallback_only": false},
    {"endpoint_name": "gcore",
     "url_format": "{base_url}/{path}?wsSecret={token}&wsTime={time}&prefix={prefix}",
     "parameters": {"base_url": "https://gog-cdn-lb.gog.com", "path": "content-system/v2/store/1136126792",
                    "token": "1111token1111", "time": 1786579399, "prefix": "/content-system/v2/store/1136126792"},
     "priority": 1, "max_fails": 100, "supports_generation": [2], "fallback_only": false}
  ]
}`

func secureLink(t *testing.T, body string) SecureLink {
	t.Helper()
	link, err := New(gogtest.Answer(200, body).Client()).SecureLink(t.Context(), 1136126792)
	if err != nil {
		t.Fatal(err)
	}
	return link
}

func TestSecureLinkReadsTheEndpoints(t *testing.T) {
	link := secureLink(t, secureLinkJSON)
	if link.ProductID != 1136126792 || link.Type != "depot" || len(link.URLs) != 2 ||
		link.URLs[0].Name != "fastly" || !slices.Equal(link.URLs[0].SupportsGeneration, []int{1, 2}) {
		t.Errorf("link %+v", link)
	}
}

func TestSecureLinkAsksWithTheDocumentedQuery(t *testing.T) {
	tr := gogtest.Answer(200, secureLinkJSON)
	if _, err := New(tr.Client()).SecureLink(t.Context(), 1136126792); err != nil {
		t.Fatal(err)
	}
	u := tr.Requests()[0].URL
	q := u.Query()
	if u.Path != "/products/1136126792/secure_link" || q.Get("generation") != "2" ||
		q.Get("path") != "/" ||
		q.Get("_version") != "2" {
		t.Errorf("url %s", u)
	}
}

func TestEndpointOrder(t *testing.T) {
	names := func(json string) []string {
		var out []string
		for _, e := range secureLink(t, json).Endpoints() {
			out = append(out, e.Name)
		}
		return out
	}
	if got := names(secureLinkJSON); len(got) == 0 || got[0] != "fastly" {
		t.Errorf("order %v", got)
	}
	if got := names(
		strings.Replace(secureLinkJSON, "[1, 2]", "[1]", 1),
	); slices.Contains(got, "fastly") ||
		len(got) == 0 {
		t.Errorf("order %v includes an endpoint without generation 2", got)
	}
	fallbackFastly := strings.Replace(
		secureLinkJSON,
		`"fallback_only": false`,
		`"fallback_only": true`,
		1,
	)
	if got := names(fallbackFastly); len(got) < 2 || got[len(got)-1] != "fastly" {
		t.Errorf("order %v does not put the fallback last", got)
	}
}

func TestChunkURLForAPathSuffixTemplate(t *testing.T) {
	got, err := secureLink(t, secureLinkJSON).URLs[0].ChunkURL(chunkHash)
	want := "https://gog-cdn-fastly.gog.com/token=nva=1786579399~dirs=4~token=0000token0000" +
		"/content-system/v2/store/1136126792/12/c3/12c3cf8103ef7d265a5cb50688f86ee7"
	if err != nil || got != want {
		t.Errorf("got %s, %v", got, err)
	}
}

func TestChunkURLWhenQueryParametersFollowThePath(t *testing.T) {
	got, err := secureLink(t, secureLinkJSON).URLs[1].ChunkURL(chunkHash)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(got)
	if u.Path != "/content-system/v2/store/1136126792/12/c3/12c3cf8103ef7d265a5cb50688f86ee7" ||
		u.Query().Get("wsSecret") != "1111token1111" {
		t.Errorf("url %s", got)
	}
}

func TestShard(t *testing.T) {
	if got, err := Shard(chunkHash); err != nil || got != "12/c3/12c3cf8103ef7d265a5cb50688f86ee7" {
		t.Errorf("got %s, %v", got, err)
	}
	for _, hash := range []string{"", "   ", "abc"} {
		if _, err := Shard(hash); err == nil {
			t.Errorf("sharded %q", hash)
		}
	}
	if got, _ := MetaURL(
		"7a15417223b2cc2328271e7bbcb65fc2",
	); got != "https://cdn.gog.com/content-system/v2/meta/7a/15/7a15417223b2cc2328271e7bbcb65fc2" {
		t.Errorf("meta url %s", got)
	}
}

const manifestJSON = `{"version":2,"baseProductId":"1136126792"}`

func zlibbed(data []byte) []byte {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Bytes()
}

func TestInflate(t *testing.T) {
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write([]byte(manifestJSON))
	_ = w.Close()
	for name, payload := range map[string][]byte{
		"zlib":  zlibbed([]byte(manifestJSON)),
		"gzip":  gz.Bytes(),
		"plain": []byte(manifestJSON),
	} {
		if got, err := Inflate(payload); err != nil || string(got) != manifestJSON {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	if got, err := Inflate(nil); err != nil || len(got) != 0 {
		t.Errorf("empty: got %q, %v", got, err)
	}
	// Depot chunks are file content: bytes that are not UTF-8 survive.
	original := make([]byte, 512)
	_, _ = rand.Read(original)
	if got, err := Inflate(zlibbed(original)); err != nil || !bytes.Equal(got, original) {
		t.Errorf("binary: %v", err)
	}
}

func TestMetaFetchesAndInflatesABlobByHash(t *testing.T) {
	tr := &gogtest.Transport{
		Respond: func(*http.Request, int) *http.Response { return gogtest.Bytes(200, zlibbed([]byte(manifestJSON))) },
	}
	got, err := NewCDN(tr.Client()).Meta(t.Context(), "7a15417223b2cc2328271e7bbcb65fc2")
	if err != nil || string(got) != manifestJSON {
		t.Errorf("got %q, %v", got, err)
	}
	if tr.URLs()[0] != "https://cdn.gog.com/content-system/v2/meta/7a/15/7a15417223b2cc2328271e7bbcb65fc2" {
		t.Errorf("url %s", tr.URLs()[0])
	}
}

func TestMetaAtFollowsABuildLinkVerbatim(t *testing.T) {
	tr := &gogtest.Transport{
		Respond: func(*http.Request, int) *http.Response { return gogtest.Bytes(200, zlibbed([]byte(manifestJSON))) },
	}
	link := "https://gog-cdn-fastly.gog.com/content-system/v2/meta/7a/15/7a15417223b2cc2328271e7bbcb65fc2"
	if _, err := NewCDN(tr.Client()).MetaAt(t.Context(), link); err != nil || tr.URLs()[0] != link {
		t.Errorf("urls %q, %v", tr.URLs(), err)
	}
}

func TestAMissingBlob(t *testing.T) {
	_, err := NewCDN(
		gogtest.Answer(http.StatusNotFound, "gone").Client(),
	).Meta(t.Context(), "7a15417223b2cc2328271e7bbcb65fc2")
	if !gog.IsStatus(err, http.StatusNotFound) {
		t.Errorf("err %v", err)
	}
}
