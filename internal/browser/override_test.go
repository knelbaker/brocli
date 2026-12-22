package browser

import (
	"testing"

	"github.com/chromedp/cdproto/network"
)

func TestPlaytestAccessURLPattern(t *testing.T) {
	got, err := playtestAccessURLPattern("1537690962")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "https://apis.roblox.com/guac-v2/v1/playtest-access/1537690962*"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, invalid := range []string{"", "0", "123*", "123/456", "abc"} {
		if _, err := playtestAccessURLPattern(invalid); err == nil {
			t.Errorf("expected error for invalid place ID %q", invalid)
		}
	}
}

func TestMatchesPlaytestAccess(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rawURL  string
		placeID string
		want    bool
	}{
		{"exact", "https://apis.roblox.com/guac-v2/v1/playtest-access/1537690962", "1537690962", true},
		{"with query", "https://apis.roblox.com/guac-v2/v1/playtest-access/1537690962?foo=bar", "1537690962", true},
		{"default https port", "https://apis.roblox.com:443/guac-v2/v1/playtest-access/1537690962", "1537690962", true},
		{"prefix collision", "https://apis.roblox.com/guac-v2/v1/playtest-access/15376909620", "1537690962", false},
		{"different place", "https://apis.roblox.com/guac-v2/v1/playtest-access/999", "1537690962", false},
		{"trailing slash", "https://apis.roblox.com/guac-v2/v1/playtest-access/1537690962/", "1537690962", false},
		{"http scheme", "http://apis.roblox.com/guac-v2/v1/playtest-access/1537690962", "1537690962", false},
		{"wrong host", "https://example.com/guac-v2/v1/playtest-access/1537690962", "1537690962", false},
		{"custom port", "https://apis.roblox.com:8443/guac-v2/v1/playtest-access/1537690962", "1537690962", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchesPlaytestAccess(tc.rawURL, tc.placeID); got != tc.want {
				t.Errorf("matchesPlaytestAccess(%q, %q) = %v, want %v", tc.rawURL, tc.placeID, got, tc.want)
			}
		})
	}
}

func TestPlaytestResponseHeaders(t *testing.T) {
	headerMap := func(headers network.Headers) map[string]string {
		got := map[string]string{}
		for _, h := range playtestResponseHeaders(headers) {
			got[h.Name] = h.Value
		}
		return got
	}

	defaultHeaders := headerMap(nil)
	if defaultHeaders["Content-Type"] != "application/json" ||
		defaultHeaders["Access-Control-Allow-Origin"] != "https://play.roblox.com" ||
		defaultHeaders["Access-Control-Allow-Credentials"] != "true" ||
		defaultHeaders["Vary"] != "Origin" {
		t.Fatalf("unexpected default headers: %v", defaultHeaders)
	}

	robloxHeaders := headerMap(network.Headers{"origin": "https://www.roblox.com"})
	if robloxHeaders["Access-Control-Allow-Origin"] != "https://www.roblox.com" {
		t.Fatalf("unexpected roblox origin headers: %v", robloxHeaders)
	}

	otherHeaders := headerMap(network.Headers{"Origin": "https://evil.example"})
	if _, ok := otherHeaders["Access-Control-Allow-Origin"]; ok {
		t.Fatalf("unexpected CORS header for non-Roblox origin: %v", otherHeaders)
	}
	if otherHeaders["Content-Type"] != "application/json" {
		t.Fatalf("missing Content-Type header: %v", otherHeaders)
	}
}

func TestInterceptionStays(t *testing.T) {
	for value, want := range map[string]bool{"": false, "0": false, "1": true, "yes": true} {
		got := interceptionStays(func(name string) string {
			if name != "BROCLI_KEEP_INTERCEPTION" {
				t.Errorf("read %q", name)
			}
			return value
		})
		if got != want {
			t.Errorf("BROCLI_KEEP_INTERCEPTION=%q: got %v, want %v", value, got, want)
		}
	}
}
