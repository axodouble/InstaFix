package model

type ViewsData struct {
	Card        string
	Title       string `default:"m.jas.pe"`
	ImageURL    string `default:""`
	VideoURL    string `default:""`
	URL         string
	Description string
	OEmbedURL   string
	Width       int `default:"400"`
	Height      int `default:"400"`
}

type OEmbedData struct {
	Text string
	URL  string
}

// DownloadData is the small view model for a reel's human download page.
type DownloadData struct {
	PostID string
	URL    string
}
