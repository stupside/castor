package source

import (
	"net/http"
	"net/url"
	"testing"
)

func TestCredentialsStayOnTheSiteTheyWereCapturedFor(t *testing.T) {
	for _, tc := range []struct {
		home, to string
		kept     bool
	}{
		{"https://www.films.example/a.m3u8", "https://www.films.example:8443/b.ts", true},
		{"https://www.films.example/a.m3u8", "https://CDN.films.example/b.ts", true},
		{"https://www.films.example/a.m3u8", "https://cdn.other.example/b.ts", false},
		{"https://films.co.uk/a.m3u8", "https://other.co.uk/b.ts", false},
		{"https://one.github.io/a.m3u8", "https://two.github.io/b.ts", false},
		{"http://192.168.1.2/a.m3u8", "http://192.168.1.2/b.ts", true},
		{"http://192.168.1.2/a.m3u8", "http://10.0.1.2/b.ts", false},
		{"http://nas/a.m3u8", "http://nas/b.ts", true},
		{"http://nas/a.m3u8", "http://router/b.ts", false},
	} {
		home, _ := url.Parse(tc.home)
		to, _ := url.Parse(tc.to)
		captured := http.Header{
			"Cookie":        {"session=1"},
			"Authorization": {"Bearer x"},
			"Referer":       {"https://player.example/"},
			"Origin":        {"https://player.example"},
			"User-Agent":    {"Browser"},
		}
		got := HeadersFor(home, to, captured)
		if kept := got.Get("Cookie") != "" && got.Get("Authorization") != ""; kept != tc.kept ||
			(!kept && (got.Get("Cookie") != "" || got.Get("Authorization") != "")) {
			t.Errorf("%s to %s carries %v, want credentials kept: %v", tc.home, tc.to, got, tc.kept)
		}
		if got.Get("Referer") == "" || got.Get("Origin") == "" || got.Get("User-Agent") == "" {
			t.Errorf("%s to %s lost what a CDN checks: %v", tc.home, tc.to, got)
		}
		if captured.Get("Cookie") == "" {
			t.Error("the captured headers were changed")
		}
	}
}
