package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

var VideoProxyAddr string

func Videos(w http.ResponseWriter, r *http.Request) {
	postID := chi.URLParam(r, "postID")
	mediaNum, err := strconv.Atoi(chi.URLParam(r, "mediaNum"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	item, err := getMediaData(postID)
	if err != nil || item == nil || len(item.Medias) == 0 {
		// The post could not be scraped (e.g. Instagram checkpointed it) or
		// has no media. Return 404 rather than a bare 500: from the client's
		// perspective the media simply does not exist, and we must not leak
		// internal error text.
		http.NotFound(w, r)
		return
	}

	// Redirect to image URL
	if mediaNum > len(item.Medias) {
		return
	}
	videoURL := item.Medias[max(1, mediaNum)-1].URL

	// Redirect to proxy if not TelegramBot in User-Agent
	if strings.Contains(r.Header.Get("User-Agent"), "TelegramBot") {
		http.Redirect(w, r, videoURL, http.StatusFound)
		return
	}
	http.Redirect(w, r, VideoProxyAddr+videoURL, http.StatusFound)
}
