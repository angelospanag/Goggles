package library

import "testing"

func TestPlatformsString(t *testing.T) {
	for p, want := range map[Platforms]string{0: "", Mac: "Mac", Windows | Linux: "Windows/Linux", Windows | Mac | Linux: "Windows/Mac/Linux"} {
		if got := p.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", p, got, want)
		}
	}
}
