package handlers

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	scraper "instafix/handlers/scraper"

	"github.com/go-chi/chi/v5"
)

// getMediaData is a variable so tests can provide cached media without
// reaching Instagram.
var getMediaData = scraper.GetData

var downloadClient = &http.Client{
	Transport: transport,
	Timeout:   5 * time.Minute,
}

var unsafeFilenameChars = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// Download streams the reel's video (or the first available media) as an
// attachment. It is only linked for reel/TV posts, but the endpoint itself
// accepts any post the scraper knows.
func Download(w http.ResponseWriter, r *http.Request) {
	postID := chi.URLParam(r, "postID")

	item, err := getMediaData(postID)
	if err != nil || item == nil || len(item.Medias) == 0 {
		redirectToInstagram(w, r, postID)
		return
	}

	media := item.Medias[0]
	isVideo := false
	for _, candidate := range item.Medias {
		if strings.Contains(candidate.TypeName, "Video") {
			media = candidate
			isVideo = true
			break
		}
	}

	ext := "jpg"
	contentType := "image/jpeg"
	if isVideo {
		ext = "mp4"
		contentType = "video/mp4"
	}

	target := media.URL
	if isVideo && VideoProxyAddr != "" {
		target = VideoProxyAddr + media.URL
	}
	if target == "" {
		redirectToInstagram(w, r, postID)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, http.NoBody)
	if err != nil {
		slog.Error("Failed to build download request", "postID", postID, "err", err)
		redirectToInstagram(w, r, postID)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://www.instagram.com/")

	resp, err := downloadClient.Do(req)
	if err != nil {
		slog.Error("Failed to fetch media for download", "postID", postID, "err", err)
		redirectToInstagram(w, r, postID)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		slog.Error("Media download returned an error", "postID", postID, "status", resp.StatusCode)
		redirectToInstagram(w, r, postID)
		return
	}

	name := "instafix-" + safeFilenamePart(postID) + "." + ext
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if resp.ContentLength > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}

	if _, err := io.Copy(w, resp.Body); err != nil {
		slog.Error("Failed to stream media download", "postID", postID, "err", err)
	}
}

func redirectToInstagram(w http.ResponseWriter, r *http.Request, postID string) {
	target := "https://www.instagram.com/"
	if postID != "" {
		target = "https://instagram.com/reel/" + url.PathEscape(postID) + "/"
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func safeFilenamePart(postID string) string {
	name := unsafeFilenameChars.ReplaceAllString(postID, "")
	if name == "" {
		return "reel"
	}
	return name
}
