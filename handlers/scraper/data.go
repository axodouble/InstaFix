package handlers

import (
	"bytes"
	_ "embed"
	"errors"
	"instafix/utils"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/kelindar/binary"
	"github.com/klauspost/compress/gzhttp"
	"github.com/klauspost/compress/zstd"
	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"
	"github.com/tidwall/gjson"
	bolt "go.etcd.io/bbolt"
	"golang.org/x/net/html"
	"golang.org/x/sync/singleflight"
)

var (
	RemoteScraperAddr string
	ErrNotFound       = errors.New("post not found")
	timeout           = 5 * time.Second
	transport         http.RoundTripper
	transportNoProxy  *http.Transport
	sflightScraper    singleflight.Group
	remoteZSTDReader  *zstd.Decoder
)

// crawlerUA makes Instagram serve the legacy server-rendered page (with a
// playable DASH <BaseURL> / shortcode_media video_url) instead of the empty
// client-side JS shell it returns to normal browser User-Agents.
const crawlerUA = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"

//go:embed dictionary.bin
var zstdDict []byte

type Media struct {
	TypeName string
	URL      string
}

type InstaData struct {
	PostID   string
	Username string
	Caption  string
	Medias   []Media
}

func init() {
	var err error
	transport = gzhttp.Transport(http.DefaultTransport, gzhttp.TransportAlwaysDecompress(true))
	transportNoProxy = http.DefaultTransport.(*http.Transport).Clone()
	transportNoProxy.Proxy = nil // Skip any proxy

	remoteZSTDReader, err = zstd.NewReader(nil, zstd.WithDecoderLowmem(true), zstd.WithDecoderDicts(zstdDict))
	if err != nil {
		panic(err)
	}
}

func GetData(postID string) (*InstaData, error) {
	if len(postID) == 0 || (postID[0] != 'C' && postID[0] != 'D' && postID[0] != 'B') {
		return nil, errors.New("postID is not a valid Instagram post ID")
	}

	i := &InstaData{PostID: postID}
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("data"))
		if b == nil {
			return nil
		}
		v := b.Get([]byte(postID))
		if v == nil {
			return nil
		}
		err := binary.Unmarshal(v, i)
		if err != nil {
			return err
		}
		slog.Debug("Data parsed from cache", "postID", postID)
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Successfully parsed from cache
	if len(i.Medias) != 0 {
		return i, nil
	}

	ret, err, _ := sflightScraper.Do(postID, func() (interface{}, error) {
		item := new(InstaData)
		item.PostID = postID
		if err := item.ScrapeData(); err != nil {
			slog.Error("Failed to scrape data from Instagram", "postID", item.PostID, "err", err)
			return nil, err
		}

		// Replace all media urls cdn to scontent.cdninstagram.com
		for n, media := range item.Medias {
			u, err := url.Parse(media.URL)
			if err != nil {
				slog.Error("Failed to parse media URL", "postID", item.PostID, "err", err)
				return false, err
			}
			u.Host = "scontent.cdninstagram.com"
			item.Medias[n].URL = u.String()
		}

		bb, err := binary.Marshal(item)
		if err != nil {
			slog.Error("Failed to marshal data", "postID", item.PostID, "err", err)
			return false, err
		}

		err = DB.Batch(func(tx *bolt.Tx) error {
			dataBucket := tx.Bucket([]byte("data"))
			if dataBucket == nil {
				return nil
			}
			dataBucket.Put(utils.S2B(item.PostID), bb)

			ttlBucket := tx.Bucket([]byte("ttl"))
			if ttlBucket == nil {
				return nil
			}
			expTime := strconv.FormatInt(time.Now().Add(24*time.Hour).UnixNano(), 10)
			ttlBucket.Put(utils.S2B(expTime), utils.S2B(item.PostID))
			return nil
		})
		if err != nil {
			slog.Error("Failed to save data to cache", "postID", item.PostID, "err", err)
			return false, err
		}
		return item, nil
	})
	if err != nil {
		return nil, err
	}
	return ret.(*InstaData), nil
}

func (i *InstaData) ScrapeData() error {
	// Scrape from remote scraper if available
	if len(RemoteScraperAddr) > 0 {
		remoteClient := http.Client{Transport: transportNoProxy, Timeout: timeout}
		req, err := http.NewRequest("GET", RemoteScraperAddr+"/scrape/"+i.PostID, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept-Encoding", "zstd.dict")
		res, err := remoteClient.Do(req)
		if err == nil && res != nil {
			defer res.Body.Close()
			remoteData, err := io.ReadAll(res.Body)
			if err == nil && res.StatusCode == 200 {
				remoteDecomp, err := remoteZSTDReader.DecodeAll(remoteData, nil)
				if err != nil {
					return err
				}
				if err := binary.Unmarshal(remoteDecomp, i); err == nil {
					if len(i.Username) > 0 {
						slog.Info("Data parsed from remote scraper", "postID", i.PostID)
						return nil
					}
				}
			}
			slog.Error("Failed to scrape data from remote scraper", "postID", i.PostID, "status", res.StatusCode, "err", err)
		}
		if err != nil {
			slog.Error("Failed when trying to scrape data from remote scraper", "postID", i.PostID, "err", err)
		}
	}

	// Instagram no longer serves the embed page to normal browser User-Agents
	// (it returns an empty client-side JS shell). It still serves the legacy
	// server-rendered page to search-engine crawlers, so every fetch below uses
	// a crawler User-Agent.
	client := http.Client{Transport: transport, Timeout: timeout}

	// 1) The captioned embed page: gives username, caption, and (for
	//    unblocked posts) a video_url. It is the canonical source.
	body := i.fetchBody(client, "https://www.instagram.com/p/"+i.PostID+"/embed/captioned/")
	if err := i.scrapeFromBody(body); err != nil || len(i.Medias) == 0 {
		return ErrNotFound
	}

	// 2) If the embed page has no playable video (Instagram blocks the video
	//    on embed pages with "WatchOnInstagram"), the main post page still
	//    exposes a DASH MPD manifest with a playable <BaseURL>. Re-fetch the
	//    post page and upgrade the media URL to the real stream, keeping the
	//    username/caption already obtained from the embed page.
	if !i.hasPlayableVideo() {
		postPath := "https://www.instagram.com/reel/" + i.PostID + "/"
		if isImagePost(i) {
			postPath = "https://www.instagram.com/p/" + i.PostID + "/"
		}
		body2 := i.fetchBody(client, postPath)
		if base := extractDASHBaseURL(body2); base != "" {
			// Replace/append the playable video stream.
			for n := range i.Medias {
				if strings.Contains(i.Medias[n].TypeName, "Video") {
					i.Medias[n].URL = base
				}
			}
			if len(i.Medias) == 0 {
				i.Medias = []Media{{TypeName: "GraphVideo", URL: base}}
			}
		}
	}

	// Failed to scrape any usable data.
	if len(i.Medias) == 0 {
		return ErrNotFound
	}
	return nil
}

// isImagePost reports whether all scraped media are images (no video), which
// selects the /p/ page over /reel/ for the manifest fallback.
func isImagePost(i *InstaData) bool {
	if len(i.Medias) == 0 {
		return false
	}
	for _, m := range i.Medias {
		if strings.Contains(m.TypeName, "Video") {
			return false
		}
	}
	return true
}

// fetchBody GETs the given Instagram page URL with a crawler User-Agent
// (Instagram serves the legacy server-rendered page to crawlers), retrying on
// transport errors. Returns nil on failure.
func (i *InstaData) fetchBody(client http.Client, pageURL string) []byte {
	var body []byte
	for retries := 0; retries < 3; retries++ {
		req, err := http.NewRequest("GET", pageURL, nil)
		if err != nil {
			slog.Error("Failed to build request", "url", pageURL, "err", err)
			return nil
		}
		req.Header.Set("User-Agent", crawlerUA)
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")

		res, err := client.Do(req)
		if err != nil {
			slog.Error("Failed to fetch page", "url", pageURL, "err", err)
			continue
		}
		b, rerr := io.ReadAll(res.Body)
		res.Body.Close()
		if rerr != nil || res.StatusCode != 200 {
			slog.Error("Failed to read page", "url", pageURL, "status", res.StatusCode, "err", rerr)
			continue
		}
		body = b
		break
	}
	return body
}

// hasPlayableVideo reports whether any scraped video media is a real video
// stream rather than an image thumbnail. Instagram's display_url (thumbnail)
// and DASH <BaseURL> both live on the cdninstagram.com / fbcdn.net hosts, so
// the host alone cannot distinguish them. A playable stream is identified by
// an .mp4 extension or a DASH "/o1/" object path; a thumbnail is a .jpg.
func (i *InstaData) hasPlayableVideo() bool {
	for _, m := range i.Medias {
		if !strings.Contains(m.TypeName, "Video") {
			continue
		}
		u := strings.ToLower(m.URL)
		if strings.HasSuffix(u, ".jpg") || strings.Contains(u, "dst-jpg") {
			continue // thumbnail, not a stream
		}
		if strings.HasSuffix(u, ".mp4") || strings.Contains(u, "/o1/") {
			return true
		}
	}
	return false
}

// scrapeFromBody parses a single fetched page body (crawler- or
// browser-rendered) into the InstaData, extracting username, caption and
// media. It tries, in order: the embedded DASH MPD manifest (playable video
// BaseURL), the shortcode_media JSON (video_url / display_url), and the old
// embed-HTML markup. The first source that yields media wins.
func (i *InstaData) scrapeFromBody(body []byte) error {
	if len(body) == 0 {
		return ErrNotFound
	}

	// 1) DASH MPD manifest -> playable video BaseURL.
	if base := extractDASHBaseURL(body); base != "" {
		i.Username = extractUsername(body)
		i.Caption = extractCaption(body)
		i.Medias = []Media{{TypeName: "GraphVideo", URL: base}}
		return nil
	}

	// 2) shortcode_media / xdt_shortcode_media JSON.
	if item, ok := extractShortcodeMedia(body); ok {
		return i.fillFromShortcode(item)
	}

	// 3) Legacy embed-HTML markup (.EmbeddedMediaVideo / .EmbeddedMediaImage).
	if embedHTML, err := scrapeFromEmbedHTML(body); err == nil {
		if d := gjson.Parse(embedHTML); d.Get("shortcode_media").Exists() {
			return i.fillFromShortcode(d.Get("shortcode_media"))
		}
	}

	return ErrNotFound
}

// fillFromShortcode populates username, caption and media from a
// shortcode_media gjson node (single media or sidecar carousel).
func (i *InstaData) fillFromShortcode(item gjson.Result) error {
	media := []gjson.Result{item}
	if item.Get("edge_sidecar_to_children").Exists() {
		media = item.Get("edge_sidecar_to_children.edges").Array()
	}

	i.Username = item.Get("owner.username").String()
	i.Caption = strings.TrimSpace(item.Get("edge_media_to_caption.edges.0.node.text").String())

	i.Medias = make([]Media, 0, len(media))
	for _, m := range media {
		if m.Get("node").Exists() {
			m = m.Get("node")
		}
		mediaURL := m.Get("video_url")
		if !mediaURL.Exists() {
			mediaURL = m.Get("display_url")
		}
		i.Medias = append(i.Medias, Media{
			TypeName: m.Get("__typename").String(),
			URL:      mediaURL.String(),
		})
	}

	if len(i.Medias) == 0 {
		return ErrNotFound
	}
	return nil
}

// extractDASHBaseURL finds the highest-bandwidth playable video <BaseURL> in
// an embedded DASH MPD manifest. The manifest may be unicode-escaped
// (\u003C / \/) or HTML-escaped in the page, so it is unescaped before
// parsing. Returns "" if no manifest is present.
func extractDASHBaseURL(body []byte) string {
	idx := bytes.Index(body, []byte("MPD"))
	if idx < 0 {
		return ""
	}
	// Grab a generous fixed window after the manifest start and unescape it.
	// (The terminator is escaped in the page, so we can't search for a literal
	// "</MPD>"; a bounded window is simpler and the manifest is small.)
	end := idx + 20000
	if end > len(body) {
		end = len(body)
	}
	chunk := unescapeManifest(string(body[idx:end]))

	// Each <Representation> carries an FBEncodingTag (e.g. dash_h264-...720p),
	// a bandwidth, and a nested <BaseURL>. Pick the highest-bandwidth video
	// representation.
	type rep struct {
		bandwidth int64
		baseURL   string
	}
	var reps []rep
	for _, m := range regexpManifestRep.FindAllStringSubmatch(chunk, -1) {
		bandwidth, _ := strconv.ParseInt(m[1], 10, 64)
		base := m[2]
		reps = append(reps, rep{bandwidth, base})
	}
	if len(reps) == 0 {
		return ""
	}
	best := reps[0]
	for _, r := range reps[1:] {
		if r.bandwidth > best.bandwidth {
			best = r
		}
	}
	if !strings.HasPrefix(best.baseURL, "http") {
		return ""
	}
	return best.baseURL
}

// unescapeManifest reverses the escaping Instagram applies to the embedded
// manifest. The manifest is double-escaped in the page: structural chars are
// \u003C / \u003E, slashes are \/, percents are \u0025, and attribute quotes
// are backslash-escaped (\" and \\). It reverses all of them plus HTML
// entities so the XML can be parsed.
func unescapeManifest(s string) string {
	s = strings.ReplaceAll(s, `\u003C`, "<")
	s = strings.ReplaceAll(s, `\u003E`, ">")
	s = strings.ReplaceAll(s, `\/`, "/")
	s = strings.ReplaceAll(s, `\u0025`, "%")
	// Attribute quotes are double-escaped: \\" -> \" -> ". Unescape the
	// backslash pair first, then the quote.
	s = strings.ReplaceAll(s, `\\`, `\`)
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.ReplaceAll(s, "&amp;", "&")
	return s
}

// regexpManifestRep matches a <Representation> element: captures its
// bandwidth and the text of its nested <BaseURL>.
var regexpManifestRep = regexp.MustCompile(`<Representation[^>]*?bandwidth="(-?\d+)"[^>]*?>(?:.*?<BaseURL[^>]*>)?([^<]*)</BaseURL>`)

// extractShortcodeMedia locates and parses the shortcode_media JSON blob in a
// page. It first scans for a JS string token containing "shortcode_media"
// (the TimeSliceImpl payload) and falls back to a raw substring search.
func extractShortcodeMedia(body []byte) (gjson.Result, bool) {
	// Preferred: the TimeSliceImpl script string (properly escaped JSON).
	var found []byte
	for _, line := range bytes.Split(body, []byte("\n")) {
		if bytes.Contains(line, []byte("shortcode_media")) {
			found = line
			break
		}
	}
	if found != nil {
		scriptText := found
		if gt := bytes.Index(scriptText, []byte(">")); gt >= 0 {
			scriptText = scriptText[gt+1:]
		}
		lexer := js.NewLexer(parse.NewInputBytes(scriptText))
		for {
			tt, text := lexer.Next()
			if tt == js.ErrorToken || text == nil {
				break
			}
			if tt == js.StringToken && bytes.Contains(text, []byte("shortcode_media")) {
				text = text[1 : len(text)-1]
				unescapeData := utils.UnescapeJSONString(utils.B2S(text))
				if !gjson.Valid(unescapeData) {
					continue
				}
				if d := gjson.Parse(unescapeData); d.Get("gql_data.shortcode_media").Exists() {
					return d.Get("gql_data.shortcode_media"), true
				}
				if d := gjson.Parse(unescapeData); d.Get("gql_data.xdt_shortcode_media").Exists() {
					return d.Get("gql_data.xdt_shortcode_media"), true
				}
			}
		}
	}

	// Fallback: a raw "shortcode_media":{...} substring in the page.
	if i := bytes.Index(body, []byte(`"shortcode_media"`)); i >= 0 {
		// Find the matching object by brace-counting from the first '{'.
		start := bytes.IndexByte(body[i:], '{')
		if start < 0 {
			return gjson.Result{}, false
		}
		start += i
		depth := 0
		end := start
		for ; end < len(body); end++ {
			switch body[end] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end++
					goto done
				}
			}
		}
	done:
		cand := utils.B2S(body[start:end])
		if gjson.Valid(cand) {
			if d := gjson.Parse(cand); d.Exists() {
				return d, true
			}
		}
	}

	return gjson.Result{}, false
}

// extractMetaContent returns the raw content of a <meta property|name> tag.
func extractMetaContent(body []byte, name string) string {
	for _, attr := range []string{`property="`, `name="`} {
		needle := attr + name + `" content="`
		if i := bytes.Index(body, []byte(needle)); i >= 0 {
			rest := body[i+len(needle):]
			if j := bytes.IndexByte(rest, '"'); j >= 0 {
				return html.UnescapeString(utils.B2S(rest[:j]))
			}
		}
	}
	return ""
}

// extractUsername finds the poster handle. Preference order: the
// UsernameText DOM node (embed page), then the @handle inside twitter:title /
// og:title (e.g. "Full Name (@handle) • Instagram reel"), then the raw
// title with the handle stripped.
func extractUsername(body []byte) string {
	// Embed page carries a clean .UsernameText node.
	if doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body)); err == nil {
		if t := strings.TrimSpace(doc.Find(".UsernameText").Text()); t != "" {
			return t
		}
	}
	// Main pages put the handle in twitter:title / og:title.
	for _, name := range []string{"twitter:title", "og:title"} {
		title := extractMetaContent(body, name)
		if handle := extractAtHandle(title); handle != "" {
			return handle
		}
	}
	return ""
}

// extractAtHandle pulls a @handle out of a title string.
func extractAtHandle(s string) string {
	i := strings.Index(s, "@")
	if i < 0 {
		return ""
	}
	rest := s[i+1:]
	for k, r := range rest {
		if r == ' ' || r == '\t' || r == '(' || r == ')' || r == ',' || r == '.' {
			return rest[:k]
		}
	}
	return rest
}

// extractCaption finds the caption text: prefer the .Caption DOM node (embed
// page), then og:description (main pages).
func extractCaption(body []byte) string {
	if doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body)); err == nil {
		if t := strings.TrimSpace(gqTextNewLine(doc.Find(".Caption"))); t != "" {
			return t
		}
	}
	return strings.TrimSpace(extractMetaContent(body, "og:description"))
}

// Taken from https://github.com/PuerkitoBio/goquery
// Modified to add new line every <br>
func gqTextNewLine(s *goquery.Selection) string {
	// Slightly optimized vs calling Each: no single selection object created
	var sb strings.Builder
	var f func(*html.Node)
	f = func(n *html.Node) {
		if n.Type == html.TextNode {
			// Keep newlines and spaces, like jQuery
			sb.WriteString(n.Data)
		} else if n.Type == html.ElementNode && n.Data == "br" {
			sb.WriteString("\n")
		}
		if n.FirstChild != nil {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				f(c)
			}
		}
	}
	for _, n := range s.Nodes {
		f(n)
	}
	return sb.String()
}

func scrapeFromEmbedHTML(embedHTML []byte) (string, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(embedHTML))
	if err != nil {
		return "", err
	}

	// Get media URL
	typename := "GraphImage"
	embedMedia := doc.Find(".EmbeddedMediaImage")
	if embedMedia.Length() == 0 {
		typename = "GraphVideo"
		embedMedia = doc.Find(".EmbeddedMediaVideo")
	}
	mediaURL, ok := embedMedia.Attr("src")
	if !ok {
		return "", ErrNotFound
	}

	// Get username
	username := doc.Find(".UsernameText").Text()

	// Get caption
	captionComments := doc.Find(".CaptionComments")
	if captionComments.Length() > 0 {
		captionComments.Remove()
	}
	captionUsername := doc.Find(".CaptionUsername")
	if captionUsername.Length() > 0 {
		captionUsername.Remove()
	}
	caption := gqTextNewLine(doc.Find(".Caption"))

	// Check if contains WatchOnInstagram
	videoBlocked := strconv.FormatBool(bytes.Contains(embedHTML, []byte("WatchOnInstagram")))

	// Totally safe 100% valid JSON 👍
	return `{
		"shortcode_media": {
			"owner": {"username": "` + username + `"},
			"node": {"__typename": "` + typename + `", "display_url": "` + mediaURL + `"},
			"edge_media_to_caption": {"edges": [{"node": {"text": ` + utils.EscapeJSONString(caption) + `}}]},
			"dimensions": {"height": null, "width": null},
			"video_blocked": ` + videoBlocked + `
		}
	}`, nil
}
