package handlers

import (
	"errors"
	"fmt"
	scraper "instafix/handlers/scraper"
	"instafix/utils"
	"instafix/views"
	"instafix/views/model"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

func mediaidToCode(mediaID int) string {
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var shortCode string

	for mediaID > 0 {
		remainder := mediaID % 64
		mediaID /= 64
		shortCode = string(alphabet[remainder]) + shortCode
	}

	return shortCode
}

func getSharePostID(postID string) (string, error) {
	req, err := http.NewRequest("HEAD", "https://www.instagram.com/share/reel/"+postID+"/", nil)
	if err != nil {
		return postID, err
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return postID, err
	}
	defer resp.Body.Close()
	redirURL, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		return postID, err
	}
	postID = path.Base(redirURL.Path)
	if postID == "login" {
		return postID, errors.New("not logged in")
	}
	return postID, nil
}

// isReelPath reports whether this route is a reel, reel alias, or TV post.
// Image posts, carousels, and stories keep their normal redirect behaviour.
// writeBlockedPage renders a minimal honest page shown when a reel is
// checkpointed or otherwise blocked by Instagram (no media could be scraped).
// It deliberately avoids the "Ready to save" download page, which would
// promise a video that does not exist and leave the user clicking a download
// that silently redirects to Instagram.
func writeBlockedPage(w http.ResponseWriter, url string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<meta name="color-scheme" content="light dark"/>
<meta name="robots" content="noindex"/>
<title>Cannot access this reel — InstaFix</title>
<link rel="icon" type="image/svg+xml" href="/jas.svg"/>
<link rel="stylesheet" href="/style.css"/></head><body>
<a class="skip-link" href="#main">Skip to content</a>
<div class="topline"></div><div class="shell">
<header class="site-header">
  <a class="brand" href="/"><svg class="brand-mark" viewBox="0 -3 195 195" aria-hidden="true" focusable="false"><path fill="currentColor" d="m73.39,0L0,86.02c15.01,24.48,43.89,71.54,59.12,96.37,27.11-6.52,83.11-20,109.93-26.44,2.28-29.24,6.52-83.24,8.82-112.73L73.39,0Zm86.26,147.92c-23.89,5.75-71.6,17.22-95.8,23.05-14.18-23.11-37.46-61.06-51.53-83.99L76.28,12.02l91.05,37.67-7.68,98.23Z"/><path fill="currentColor" d="m29.86,119.71l32.89,53.61,98.9-23.79,4.46-56.98-19.06-50.9-17.63,27.2-23.23-45.67-23,47.32-9.66-12.16-43.67,61.38Zm44.39-30.82h0s-5.19,10.69-5.19,10.69l-9.97,4.03-11.76,9.35,26.43-37.15.5,13.08Zm34.65-21.52l-26.05,27.43,23.54-48.44,1.31,2.58,1.2,18.43Zm36.24,6.26l-21.38,22.34,4.33-10.86,17.34-26.74-.28,15.27Z"/></svg>InstaFix</a>
  <nav class="site-nav" aria-label="Primary">
    <a href="https://github.com/axodouble/InstaFix" target="_blank" rel="noopener">GitHub</a>
    <a href="https://git.jas.pe/axodouble/instafix" target="_blank" rel="noopener">git.jas.pe</a>
  </nav>
</header>
<main id="main" class="download-main"><section class="download-card">
  <p class="kicker">Unavailable</p>
  <h1>Instagram is <span class="green">blocking</span> this reel.</h1>
  <p class="download-copy">We can&rsquo;t fetch this post right now &mdash; Instagram is serving a login checkpoint instead of the video. This is set by Instagram, not InstaFix. Try again later, or open the original on Instagram where you may already be signed in.</p>
  <div class="download-actions">
    <a class="btn download-btn" href="%s" target="_blank" rel="noopener">Open on Instagram</a>
  </div>
  <p class="download-note">If you are signed in to Instagram in your own browser, the video will play there.</p>
</section></main>
</div>
</body></html>`+"\n", url)
}

func isReelPath(path string) bool {
	return strings.Contains(path, "/reel/") ||
		strings.Contains(path, "/reels/") ||
		strings.Contains(path, "/tv/")
}

func Embed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	viewsData := &model.ViewsData{}

	var err error
	postID := chi.URLParam(r, "postID")
	mediaNumParams := chi.URLParam(r, "mediaNum")
	urlQuery := r.URL.Query()
	if urlQuery == nil {
		return
	}
	if mediaNumParams == "" {
		imgIndex := urlQuery.Get("img_index")
		if imgIndex != "" {
			mediaNumParams = imgIndex
		} else {
			mediaNumParams = "0"
		}
	}
	mediaNum, err := strconv.Atoi(mediaNumParams)
	if err != nil {
		viewsData.Description = "Invalid img_index parameter"
		views.Embed(viewsData, w)
		return
	}

	// Direct is the default; use direct=0 to get the full rich embed
	directParam := urlQuery.Get("direct")
	isDirect := directParam != "0"
	isGallery, _ := strconv.ParseBool(urlQuery.Get("gallery"))

	// Get direct/gallery from header too, nginx query params is pain in the ass
	embedType := r.Header.Get("X-Embed-Type")
	if embedType == "direct" {
		isDirect = true
	} else if embedType == "gallery" {
		isGallery = true
	}

	// Stories use mediaID (int) instead of postID
	if strings.Contains(r.URL.Path, "/stories/") {
		mediaID, err := strconv.Atoi(postID)
		if err != nil {
			viewsData.Description = "Invalid postID"
			views.Embed(viewsData, w)
			return
		}
		postID = mediaidToCode(mediaID)
	} else if strings.Contains(r.URL.Path, "/share/") {
		postID, err = getSharePostID(postID)
		if err != nil && len(scraper.RemoteScraperAddr) == 0 {
			slog.Error("Failed to get new postID from share URL", "postID", postID, "err", err)
			viewsData.Description = "Failed to get new postID from share URL"
			views.Embed(viewsData, w)
			return
		}
	}

	// If User-Agent is not bot, redirect to Instagram. Reels get a small
	// download page instead, so a browser can save the video without a scrape.
	viewsData.Title = "InstaFix"
	viewsData.URL = "https://instagram.com" + strings.Replace(r.URL.RequestURI(), "/"+mediaNumParams, "", 1)
	if !utils.IsBot(r.Header.Get("User-Agent")) {
		if isReelPath(r.URL.Path) {
			// A real browser reached a reel. Before promising "ready", confirm
			// the post is actually scrapable; otherwise Instagram has
			// checkpointed/blocked it and we would show a false "ready" page
			// whose download silently bounces back to Instagram.
			item, derr := getMediaData(postID)
			if derr != nil || item == nil || len(item.Medias) == 0 {
				writeBlockedPage(w, viewsData.URL)
				return
			}
			views.Download(&model.DownloadData{PostID: postID, URL: viewsData.URL}, w)
			return
		}
		http.Redirect(w, r, viewsData.URL, http.StatusFound)
		return
	}

	item, err := scraper.GetData(postID)
	if err != nil || len(item.Medias) == 0 {
		http.Redirect(w, r, viewsData.URL, http.StatusFound)
		return
	}

	if mediaNum > len(item.Medias) {
		viewsData.Description = "Media number out of range"
		views.Embed(viewsData, w)
		return
	} else if len(item.Username) == 0 {
		viewsData.Description = "Post not found"
		views.Embed(viewsData, w)
		return
	}

	var sb strings.Builder
	sb.Grow(32) // 32 bytes should be enough for most cases

	viewsData.Title = "@" + item.Username
	// Gallery do not have any caption
	if !isGallery {
		viewsData.Description = item.Caption
		if len(viewsData.Description) > 255 {
			viewsData.Description = utils.Substr(viewsData.Description, 0, 250) + "..."
		}
	}

	typename := item.Medias[max(1, mediaNum)-1].TypeName
	isImage := strings.Contains(typename, "Image") || strings.Contains(typename, "StoryVideo")
	switch {
	case mediaNum == 0 && isImage && len(item.Medias) > 1:
		viewsData.Card = "summary_large_image"
		sb.WriteString("/grid/")
		sb.WriteString(postID)
		viewsData.ImageURL = sb.String()
	case isImage:
		viewsData.Card = "summary_large_image"
		sb.WriteString("/images/")
		sb.WriteString(postID)
		sb.WriteString("/")
		sb.WriteString(strconv.Itoa(max(1, mediaNum)))
		viewsData.ImageURL = sb.String()
	default:
		viewsData.Card = "player"
		sb.WriteString("/videos/")
		sb.WriteString(postID)
		sb.WriteString("/")
		sb.WriteString(strconv.Itoa(max(1, mediaNum)))
		viewsData.VideoURL = sb.String()
		// Reels are portrait 9:16. Set player dimensions so the embed player
		// box is sized (Discord ignores 0).
		viewsData.Width = 400
		viewsData.Height = 400

		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		viewsData.OEmbedURL = scheme + "://" + r.Host + "/oembed?text=" + url.QueryEscape(viewsData.Description) + "&url=" + viewsData.URL
	}
	if isDirect {
		http.Redirect(w, r, sb.String(), http.StatusFound)
		return
	}

	views.Embed(viewsData, w)
}
