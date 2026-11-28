package handlers

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These tests exercise the scrape logic against *minimal synthetic* pages that
// reproduce the exact escaping Instagram uses in its server-rendered (crawler
// UA) HTML — no large captured files are stored in the repo.
//
//   - syntheticReelPage: a /reel/ page whose embedded DASH MPD manifest is
//     escaped the way Instagram emits it: structural tags as \u003C / \u003E,
//     slashes as \/, percents as \u0025, and attribute quotes double-escaped
//     as \\" . It carries three video Representations at different bandwidths.
//   - syntheticEmbedPage: an /embed/captioned/ page with a .UsernameText node,
//     a .Caption node, and a double-escaped (\\") shortcode_media JSON blob
//     (the TimeSliceImpl payload) whose video is WatchOnInstagram-blocked, so
//     it yields only a thumbnail display_url.
//
// Root cause these guard against (Nov 2026): Instagram returns an empty JS
// shell to normal browser UAs, so the scraper must read the crawler-rendered
// page and pull the playable DASH <BaseURL> out of the manifest.

// syntheticReelPage builds a minimal reel page with an escaped DASH MPD
// manifest. Raw string literals are used so the backslashes are literal and
// exactly match Instagram's escaping: tags as \u003C/\u003E, slashes as \/,
// and attribute quotes as \\" (double-escaped).
func syntheticReelPage() []byte {
	return []byte(`<!DOCTYPE html><html><head>` +
		`<meta name="twitter:title" content="Melissa Marie (@unapologeticallymelxoxo) \u2022 Instagram reel">` +
		`<meta property="og:description" content="Christmas magic isn't about what's inside the box."></head><body>` +
		`<script>var mpd="` +
		`\u003CMPD xmlns=\\"urn:mpeg:dash:schema:mpd:2011\\" type=\\"static\\"\u003E` +
		`\u003CPeriod\u003E\u003CAdaptationSet mimeType=\\"video\/mp4\\"\u003E` +
		`\u003CRepresentation id=\\"v360\\" bandwidth=\\"201241\\" FBEncodingTag=\\"dash_h264-basic-gen2_360p\\"\u003E` +
		`\u003CBaseURL\u003Ehttps:\/\/instagram.fper13-1.fna.fbcdn.net\/o1\/v\/t2\/f2\/m366\/STREAM360.mp4?e=1\u003C\/BaseURL\u003E\u003C\/Representation\u003E` +
		`\u003CRepresentation id=\\"v720\\" bandwidth=\\"720536\\" FBEncodingTag=\\"dash_h264-basic-gen2_720p\\"\u003E` +
		`\u003CBaseURL\u003Ehttps:\/\/instagram.fper13-1.fna.fbcdn.net\/o1\/v\/t2\/f2\/m366\/STREAM720.mp4?e=1\u003C\/BaseURL\u003E\u003C\/Representation\u003E` +
		`\u003CRepresentation id=\\"v240\\" bandwidth=\\"100000\\" FBEncodingTag=\\"dash_h264-basic-gen2_240p\\"\u003E` +
		`\u003CBaseURL\u003Ehttps:\/\/instagram.fper13-1.fna.fbcdn.net\/o1\/v\/t2\/f2\/m366\/STREAM240.mp4?e=1\u003C\/BaseURL\u003E\u003C\/Representation\u003E` +
		`\u003C\/AdaptationSet\u003E\u003C\/Period\u003E\u003C\/MPD\u003E` +
		`";</script></body></html>`)
}

// syntheticEmbedPage builds a minimal embed/captioned page with a UsernameText
// node, a Caption node, and a double-escaped (\") shortcode_media JSON blob
// whose video is blocked (only a display_url thumbnail, no video_url).
func syntheticEmbedPage() []byte {
	return []byte(`<!DOCTYPE html><html><head></head><body>` +
		`<span class="UsernameText">unapologeticallymelxoxo</span>` +
		`<div class="Caption"><a class="CaptionUsername">unapologeticallymelxoxo</a> Christmas magic isn't about the box.</div>` +
		`<script>{"gql_data":{"shortcode_media":{"__typename":"GraphVideo","is_video":true,` +
		`"owner":{"username":"unapologeticallymelxoxo"},` +
		`"display_url":"https://scontent.cdninstagram.com/thumb.jpg",` +
		`"edge_media_to_caption":{"edges":[{"node":{"text":"Christmas magic"}}]}}}}</script>` +
		`</body></html>`)
}

// TestScrapeDataReelVideo is the failing test for "all reels no longer show the
// video": the reel page's only playable source is the DASH manifest BaseURL.
// It must select the highest-bandwidth stream (720p), not a thumbnail.
func TestScrapeDataReelVideo(t *testing.T) {
	i := &InstaData{PostID: "DgQ6rY-Bbic"}
	if err := i.scrapeFromBody(syntheticReelPage()); err != nil {
		t.Fatalf("scrapeFromBody returned error: %v", err)
	}

	if len(i.Username) == 0 {
		t.Errorf("expected a username, got empty")
	}
	if !strings.Contains(i.Username, "unapologeticallymelxoxo") {
		t.Errorf("expected handle unapologeticallymelxoxo, got %q", i.Username)
	}

	if len(i.Medias) != 1 {
		t.Fatalf("expected exactly one media (the video), got %d", len(i.Medias))
	}
	m := i.Medias[0]
	if !strings.Contains(m.TypeName, "Video") {
		t.Errorf("expected a video typename, got %q", m.TypeName)
	}
	// Must be the 720p stream (highest bandwidth), not 240p/360p or a thumbnail.
	if !strings.Contains(m.URL, "STREAM720.mp4") {
		t.Errorf("expected the highest-bandwidth stream (STREAM720), got %q", m.URL)
	}
	if !i.hasPlayableVideo() {
		t.Errorf("scraped media should be a playable video")
	}
}

// TestScrapeDataEmbedMetadata: the embed page's video is blocked, so it yields
// a username and caption (from the shortcode_media JSON) but only a thumbnail
// URL. It must not crash and must not claim a playable video.
func TestScrapeDataEmbedMetadata(t *testing.T) {
	i := &InstaData{PostID: "DgQ6rY-Bbic"}
	if err := i.scrapeFromBody(syntheticEmbedPage()); err != nil {
		t.Fatalf("scrapeFromBody returned error: %v", err)
	}
	if i.Username != "unapologeticallymelxoxo" {
		t.Errorf("expected username unapologeticallymelxoxo, got %q", i.Username)
	}
	if i.Caption == "" {
		t.Errorf("expected a caption, got empty")
	}
	if i.hasPlayableVideo() {
		t.Errorf("embed page video is blocked; should not report a playable video (got %q)", i.Medias[0].URL)
	}
}

// TestScrapeDataLive hits Instagram with a real reel URL, exactly like the
// production scraper does (crawler UA), and asserts a playable video stream is
// extracted. It is gated behind INSTAFIX_TEST_LIVE=1 so the default `go test`
// run stays offline and deterministic; run it with:
//
//	INSTAFIX_TEST_LIVE=1 go test ./handlers/scraper/ -run TestScrapeDataLive -v
func TestScrapeDataLive(t *testing.T) {
	if os.Getenv("INSTAFIX_TEST_LIVE") == "" {
		t.Skip("skipping live test (set INSTAFIX_TEST_LIVE=1 to run against Instagram)")
	}
	postID := "DgQ6rY-Bbic"

	client := http.Client{Timeout: 15 * time.Second}
	body := (&InstaData{PostID: postID}).fetchBody(client, "https://www.instagram.com/reel/"+postID+"/")
	if len(body) == 0 {
		t.Fatal("failed to fetch live reel page (network/Instagram change?)")
	}

	i := &InstaData{PostID: postID}
	if err := i.scrapeFromBody(body); err != nil {
		t.Fatalf("scrapeFromBody on live page: %v", err)
	}

	if len(i.Medias) == 0 {
		t.Fatal("no media scraped from live page")
	}
	m := i.Medias[0]
	t.Logf("scraped: username=%q type=%q url=%s", i.Username, m.TypeName, m.URL)

	if !strings.Contains(m.TypeName, "Video") {
		t.Errorf("expected a video, got typename %q", m.TypeName)
	}
	if !i.hasPlayableVideo() {
		t.Errorf("live media is not a playable video stream: %q", m.URL)
	}
	// The playable stream must actually download as an MP4.
	req, _ := http.NewRequest("GET", m.URL, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("failed to download stream: %v", err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "video/mp4" {
		t.Errorf("stream Content-Type = %q, want video/mp4", ct)
	}
	head := make([]byte, 12)
	io.ReadFull(res.Body, head)
	if string(head[4:8]) != "ftyp" {
		t.Errorf("stream is not an MP4 (missing ftyp box): % x", head)
	}
}

// TestExtractShortcodeMediaEscapedJSString covers the TimeSliceImpl path: the
// real embed page carries the JSON as an escaped JS string token
// (var x="{\"gql_data\":{\"shortcode_media\":...}}"), which the lexer path
// handles. The escapes here reproduce the exact Instagram bytes.
func TestExtractShortcodeMediaEscapedJSString(t *testing.T) {
	// innerJSON is the unescaped object; the page wraps it in a JS string and
	// escapes every " to \" (the TimeSliceImpl encoding).
	innerJSON := `{"gql_data":{"shortcode_media":{"__typename":"GraphVideo","is_video":true,"owner":{"username":"someuser"},"display_url":"https://cdninstagram.com/t.jpg"}}}`
	escaped := `"` + strings.ReplaceAll(innerJSON, `"`, `\"`) + `"`
	page := "<html><body><script>var x=" + escaped + "</script></body></html>"

	item, ok := extractShortcodeMedia([]byte(page))
	if !ok {
		t.Fatal("expected to extract shortcode_media from escaped JS string")
	}
	if got := item.Get("owner.username").String(); got != "someuser" {
		t.Errorf("owner.username = %q, want someuser", got)
	}
	if item.Get("__typename").String() != "GraphVideo" {
		t.Errorf("__typename = %q, want GraphVideo", item.Get("__typename").String())
	}
}

// TestScrapeDataReelVideoViaFile confirms the same behaviour when the page is
// read from disk (mirrors the production code path that reads a fetched body).
func TestScrapeDataReelVideoViaFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "reel.html")
	if err := os.WriteFile(p, syntheticReelPage(), 0644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	i := &InstaData{PostID: "DgQ6rY-Bbic"}
	if err := i.scrapeFromBody(body); err != nil {
		t.Fatalf("scrapeFromBody: %v", err)
	}
	if !strings.Contains(i.Medias[0].URL, "STREAM720.mp4") {
		t.Errorf("expected STREAM720, got %q", i.Medias[0].URL)
	}
}
