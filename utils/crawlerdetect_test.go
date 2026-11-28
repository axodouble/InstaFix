package utils

import "testing"

func TestIsBot(t *testing.T) {
	cases := map[string]bool{
		"Mozilla/5.0 (compatible; Discordbot/2.0; +https://discordapp.com)":                 true,
		"TelegramBot (like TwitterBot)":                                                     true,
		"Mozilla/5.0 (Linux; Android 13) AppleWebKit/537.36 Discord/200.0":                  false,
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36": false,
	}
	for ua, want := range cases {
		if got := IsBot(ua); got != want {
			t.Errorf("IsBot(%q) = %v, want %v", ua, got, want)
		}
	}
}
