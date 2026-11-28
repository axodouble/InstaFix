package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	scraper "instafix/handlers/scraper"

	"github.com/go-chi/chi/v5"
)

func withFakeMedia(t *testing.T, data *scraper.InstaData, dataErr error) {
	t.Helper()
	oldGet, oldProxy := getMediaData, VideoProxyAddr
	getMediaData = func(string) (*scraper.InstaData, error) {
		return data, dataErr
	}
	VideoProxyAddr = ""
	t.Cleanup(func() {
		getMediaData = oldGet
		VideoProxyAddr = oldProxy
	})
}

func serveDownload(postID string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Get("/download/{postID}", Download)
	req := httptest.NewRequest(http.MethodGet, "/download/"+postID, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestDownloadStreamsVideoAsAttachment(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("video-bytes"))
	}))
	defer upstream.Close()

	withFakeMedia(t, &scraper.InstaData{
		PostID: "C7W7wLgOe18",
		Medias: []scraper.Media{{
			TypeName: "GraphVideo",
			URL:      upstream.URL + "/video.mp4",
		}},
	}, nil)

	rec := serveDownload("C7W7wLgOe18")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got, want := rec.Header().Get("Content-Type"), "video/mp4"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if got, want := rec.Header().Get("Content-Disposition"), `attachment; filename="instafix-C7W7wLgOe18.mp4"`; got != want {
		t.Errorf("Content-Disposition = %q, want %q", got, want)
	}
	if got, want := rec.Header().Get("X-Content-Type-Options"), "nosniff"; got != want {
		t.Errorf("X-Content-Type-Options = %q, want %q", got, want)
	}
	if got, want := rec.Body.String(), "video-bytes"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestDownloadRedirectsWhenLookupFails(t *testing.T) {
	withFakeMedia(t, nil, errors.New("not found"))

	rec := serveDownload("C7W7wLgOe18")

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if got, want := rec.Header().Get("Location"), "https://instagram.com/reel/C7W7wLgOe18/"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
}

func TestVideosReturns404WhenLookupFails(t *testing.T) {
	withFakeMedia(t, nil, errors.New("checkpoint"))

	router := chi.NewRouter()
	router.Get("/videos/{postID}/{mediaNum}", Videos)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/videos/C7W7wLgOe18/1", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (must not be a bare 500): %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

func TestImagesReturns404WhenLookupFails(t *testing.T) {
	withFakeMedia(t, nil, errors.New("checkpoint"))

	router := chi.NewRouter()
	router.Get("/images/{postID}/{mediaNum}", Images)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/images/C7W7wLgOe18/1", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (must not be a bare 500): %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

func TestIsReelPath(t *testing.T) {
	cases := map[string]bool{
		"/reel/ABC/":         true,
		"/reels/ABC/":        true,
		"/tv/ABC/":           true,
		"/someone/reel/ABC/": true,
		"/p/ABC/":            false,
		"/stories/user/123/": false,
		"/someone/p/ABC/":    false,
		"/":                  false,
	}
	for path, want := range cases {
		if got := isReelPath(path); got != want {
			t.Errorf("isReelPath(%q) = %v, want %v", path, got, want)
		}
	}
}
