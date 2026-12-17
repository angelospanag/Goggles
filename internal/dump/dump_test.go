package dump

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

// tokenResponse is the shape of a real auth.gog.com/token answer.
const tokenResponse = `{
  "access_token": "the-real-access-token",
  "refresh_token": "the-real-refresh-token",
  "expires_in": 3600,
  "token_type": "bearer",
  "user_id": "48485266454929432",
  "session_id": "the-real-session"
}`

func TestEveryCredentialInATokenResponseIsRedacted(t *testing.T) {
	got := string(RedactBody([]byte(tokenResponse)))
	for _, secret := range []string{"the-real-access-token", "the-real-refresh-token", "the-real-session", "48485266454929432"} {
		if strings.Contains(got, secret) {
			t.Errorf("%s survived:\n%s", secret, got)
		}
	}
	// The shape survives, so the dump is still useful as a fixture.
	if !strings.Contains(got, `"expires_in": 3600`) || !strings.Contains(got, "bearer") {
		t.Errorf("shape lost:\n%s", got)
	}
}

func TestCredentialsNestedAnywhereAreRedacted(t *testing.T) {
	got := RedactBody(
		[]byte(
			`{"depots":[{"clientSecret":"x","client_secret":"leaked"}],"a":{"b":{"access_token":"leaked"}}}`,
		),
	)
	if strings.Contains(string(got), "leaked") {
		t.Errorf("leaked:\n%s", got)
	}
}

func TestOrdinaryPayloadsAreLeftAlone(t *testing.T) {
	got := string(
		RedactBody([]byte(`{"username":"someone","checksum":{"games":"abc123"},"code":"en-US"}`)),
	)
	// code is a query-string concern; plenty of bodies use it innocently.
	for _, kept := range []string{"someone", "abc123", "en-US"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%s lost:\n%s", kept, got)
		}
	}
}

func TestAnythingThatIsNotJSONPassesThrough(t *testing.T) {
	for _, body := range []string{"", "   ", "<!DOCTYPE html><html><body>Sign in</body></html>"} {
		if got := string(RedactBody([]byte(body))); got != body {
			t.Errorf("%q became %q", body, got)
		}
	}
}

func TestDescribeURL(t *testing.T) {
	tests := []struct {
		url      string
		hidden   []string
		kept     []string
		verbatim bool
	}{
		{
			url: "https://auth.gog.com/token?client_id=46899977096215655&client_secret=the-real-secret" +
				"&grant_type=authorization_code&code=the-real-code&redirect_uri=https%3A%2F%2Fembed.gog.com%2F",
			hidden: []string{"the-real-secret", "the-real-code"},
			kept:   []string{"client_id=46899977096215655", "grant_type=authorization_code"},
		},
		{
			url:    "https://gog-cdn-lb.gog.com/store/ab/cd/abcd?wsSecret=the-real-token&wsTime=1786579399",
			hidden: []string{"the-real-token"},
			kept:   []string{"wsTime=1786579399"},
		},
		{
			url:      "https://embed.gog.com/account/getFilteredProducts?mediaType=1&page=2",
			verbatim: true,
		},
	}
	for _, tt := range tests {
		u, err := url.Parse(tt.url)
		if err != nil {
			t.Fatal(err)
		}
		got := DescribeURL(u)
		if tt.verbatim && got != tt.url {
			t.Errorf("%s became %s", tt.url, got)
		}
		for _, s := range tt.hidden {
			if strings.Contains(got, s) {
				t.Errorf("%s survived in %s", s, got)
			}
		}
		for _, s := range tt.kept {
			if !strings.Contains(got, s) {
				t.Errorf("%s lost from %s", s, got)
			}
		}
	}
}

func TestAResponseIsDumpedRedactedAndStillReadableDownstream(t *testing.T) {
	dir := t.TempDir()
	client := &http.Client{
		Transport: &Transport{Dir: dir, Base: gogtest.Answer(200, tokenResponse)},
	}
	resp, err := client.Get(
		"https://auth.gog.com/token?client_secret=the-real-secret&code=the-real-code",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	// The caller still sees the true response; only the dump is scrubbed.
	if body, _ := io.ReadAll(resp.Body); !strings.Contains(string(body), "the-real-access-token") {
		t.Errorf("body %s", body)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("dumped %v, %v", entries, err)
	}
	name := entries[0].Name()
	contents, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(contents), "the-real-access-token") ||
		strings.Contains(name, "the-real-secret") || strings.Contains(name, "the-real-code") {
		t.Errorf("leaked into %s:\n%s", name, contents)
	}
}
