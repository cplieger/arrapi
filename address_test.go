package arrapi

import "testing"

func TestServerAddress(t *testing.T) {
	for in, want := range map[string]string{
		"http://sonarr:8989/settings/general":           "http://sonarr:8989",
		"https://home.example/sonarr/settings/general/": "https://home.example/sonarr",
		"http://sonarr:8989/":                           "http://sonarr:8989/",
		"https://home.example/sonarr":                   "https://home.example/sonarr",
		"https://home.example/settings":                 "https://home.example/settings",
		"http://prowlarr:9696/1/api?apikey=made-up":     "http://prowlarr:9696/1/api?apikey=made-up",
		"not an address":                                "not an address",
		"":                                              "",
	} {
		if got := ServerAddress(in); got != want {
			t.Errorf("ServerAddress(%q) = %q, want %q", in, got, want)
		}
	}
}
