package netguard

import "testing"

func TestSameTarget(t *testing.T) {
	same := [][2]string{
		{"https://apprise.example.com", "https://apprise.example.com/"},
		{"https://Apprise.Example.com", "https://apprise.example.com"},
		{"https://apprise.example.com:443/x", "HTTPS://apprise.example.com/x/"},
		{"http://10.0.0.5", "http://10.0.0.5:80"},
		{"", ""},
	}
	for _, p := range same {
		if !SameTarget(p[0], p[1]) {
			t.Errorf("%q and %q differ", p[0], p[1])
		}
	}
	other := [][2]string{
		{"https://apprise.example.com", "http://apprise.example.com"},
		{"https://apprise.example.com", "https://apprise.example.com:8443"},
		{"https://apprise.example.com", "https://evil.example.com"},
		{"https://proxy.example.com/apprise", "https://proxy.example.com/other"},
		{"https://proxy.example.com/Apprise", "https://proxy.example.com/apprise"},
		{"https://example.com/x?a=1", "https://example.com/x?a=2"},
		{"https://u:p@example.com", "https://example.com"},
		{"https://example.com", ""},
		{"not a url", "not a url"},
	}
	for _, p := range other {
		if SameTarget(p[0], p[1]) {
			t.Errorf("%q and %q are the same target", p[0], p[1])
		}
	}
}
