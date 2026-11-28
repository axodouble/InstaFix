package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	scraper "instafix/handlers/scraper"

	"github.com/go-chi/chi/v5"
)

// A real (non-bot) browser User-Agent.
const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

func serveEmbed(path, ua string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Get("/reel/{postID}", Embed)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("User-Agent", ua)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// When a browser opens a reel that Instagram has checkpointed/blocked
// (GetData fails), the page must NOT claim the video is ready. It should show
// an honest "blocked" page instead, so the user isn't promised a download that
// silently redirects to Instagram.
func TestBrowserReelBlockedShowsBlockedPage(t *testing.T) {
	withFakeMedia(t, nil, errors.New("checkpoint"))

	rec := serveEmbed("/reel/C7W7wLgOe18", browserUA)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "Ready to save") || strings.Contains(body, "The video is ready") {
		t.Errorf("blocked page must not claim the video is ready; body:\n%s", body)
	}
	if !strings.Contains(body, "blocking") {
		t.Errorf("expected blocked page to explain the block; body:\n%s", body)
	}
}

// When a browser opens a reel that is actually available, the normal download
// ("ready") page is served.
func TestBrowserReelAvailableShowsDownloadPage(t *testing.T) {
	withFakeMedia(t, &scraper.InstaData{
		PostID: "C7W7wLgOe18",
		Medias: []scraper.Media{{TypeName: "GraphVideo", URL: "https://cdn.example/v.mp4"}},
	}, nil)

	rec := serveEmbed("/reel/C7W7wLgOe18", browserUA)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Ready to save") {
		t.Errorf("expected the ready download page; body:\n%s", body)
	}
}

// A non-reel path for a browser still redirects straight to Instagram
// (unchanged behaviour).
func TestBrowserNonReelRedirectsToInstagram(t *testing.T) {
	withFakeMedia(t, nil, errors.New("checkpoint"))

	router := chi.NewRouter()
	router.Get("/p/{postID}", Embed)
	req := httptest.NewRequest(http.MethodGet, "/p/C7W7wLgOe18", nil)
	req.Header.Set("User-Agent", browserUA)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if got, want := rec.Header().Get("Location"), "https://instagram.com/p/C7W7wLgOe18"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
}
