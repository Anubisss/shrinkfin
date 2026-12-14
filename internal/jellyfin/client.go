// Package jellyfin is a minimal client for the parts of the Jellyfin API that
// Shrinkfin needs: browsing movies/series/episodes, item details, artwork and
// the original-file stream URL. It authenticates with an API key, which never
// leaves the backend.
package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to one Jellyfin server.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// New creates a client.
func New(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http: &http.Client{
			// Large libraries can take a while to serialise, but a dead or
			// unreachable server should fail fast so the UI can say so.
			Timeout: 60 * time.Second,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
				IdleConnTimeout:       90 * time.Second,
				MaxIdleConnsPerHost:   8,
				ForceAttemptHTTP2:     true,
			},
		},
	}
}

// ErrNotFound is returned when an item no longer exists in Jellyfin.
var ErrNotFound = fmt.Errorf("item not found in Jellyfin")

func (c *Client) do(ctx context.Context, path string, q url.Values, out any) error {
	u := c.baseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", c.authHeader())
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// Drop the request URL (long, and noise for the UI); keep the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("cannot reach Jellyfin (%w)", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("jellyfin %s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) authHeader() string {
	return fmt.Sprintf(`MediaBrowser Client="Shrinkfin", Device="Shrinkfin", DeviceId="shrinkfin", Version="1.0", Token="%s"`, c.apiKey)
}

// SystemInfo is the subset of /System/Info/Public we show.
type SystemInfo struct {
	ServerName string `json:"ServerName"`
	Version    string `json:"Version"`
}

// Ping checks connectivity and the API key.
func (c *Client) Ping(ctx context.Context) (*SystemInfo, error) {
	var info SystemInfo
	if err := c.do(ctx, "/System/Info", nil, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// Item is the subset of BaseItemDto we use.
type Item struct {
	ID                  string            `json:"Id"`
	Name                string            `json:"Name"`
	OriginalTitle       string            `json:"OriginalTitle"`
	Type                string            `json:"Type"`
	ProductionYear      int               `json:"ProductionYear"`
	PremiereDate        string            `json:"PremiereDate"`
	RunTimeTicks        int64             `json:"RunTimeTicks"`
	SeriesID            string            `json:"SeriesId"`
	SeriesName          string            `json:"SeriesName"`
	SeasonID            string            `json:"SeasonId"`
	SeasonName          string            `json:"SeasonName"`
	IndexNumber         *int              `json:"IndexNumber"`
	ParentIndexNumber   *int              `json:"ParentIndexNumber"`
	ProductionLocations []string          `json:"ProductionLocations"`
	ImageTags           map[string]string `json:"ImageTags"`
	SeriesPrimaryTag    string            `json:"SeriesPrimaryImageTag"`
	ParentBackdropID    string            `json:"ParentBackdropItemId"`
	BackdropTags        []string          `json:"BackdropImageTags"`
	ChildCount          int               `json:"ChildCount"`
	RecursiveItemCount  int               `json:"RecursiveItemCount"`
	Status              string            `json:"Status"`
	EndDate             string            `json:"EndDate"`
	Chapters            []struct {
		Name string `json:"Name"`
	} `json:"Chapters"`
	MediaSources []MediaSource `json:"MediaSources"`
	DateCreated  string        `json:"DateCreated"`
}

// MediaSource is a file of an item.
type MediaSource struct {
	ID           string        `json:"Id"`
	Path         string        `json:"Path"`
	Protocol     string        `json:"Protocol"`
	Container    string        `json:"Container"`
	Size         int64         `json:"Size"`
	Bitrate      int64         `json:"Bitrate"`
	RunTimeTicks int64         `json:"RunTimeTicks"`
	MediaStreams []MediaStream `json:"MediaStreams"`
}

// MediaStream is a stream of a media source.
type MediaStream struct {
	Index                     int     `json:"Index"`
	Type                      string  `json:"Type"`
	Codec                     string  `json:"Codec"`
	Language                  string  `json:"Language"`
	Title                     string  `json:"Title"`
	DisplayTitle              string  `json:"DisplayTitle"`
	Profile                   string  `json:"Profile"`
	IsDefault                 bool    `json:"IsDefault"`
	IsForced                  bool    `json:"IsForced"`
	IsHearingImpaired         bool    `json:"IsHearingImpaired"`
	IsExternal                bool    `json:"IsExternal"`
	Channels                  int     `json:"Channels"`
	ChannelLayout             string  `json:"ChannelLayout"`
	BitRate                   int64   `json:"BitRate"`
	BitDepth                  int     `json:"BitDepth"`
	Width                     int     `json:"Width"`
	Height                    int     `json:"Height"`
	AverageFrameRate          float64 `json:"AverageFrameRate"`
	RealFrameRate             float64 `json:"RealFrameRate"`
	VideoRange                string  `json:"VideoRange"`
	VideoRangeType            string  `json:"VideoRangeType"`
	ColorTransfer             string  `json:"ColorTransfer"`
	ColorPrimaries            string  `json:"ColorPrimaries"`
	DvProfile                 int     `json:"DvProfile"`
	DvLevel                   int     `json:"DvLevel"`
	RpuPresentFlag            int     `json:"RpuPresentFlag"`
	ElPresentFlag             int     `json:"ElPresentFlag"`
	BlPresentFlag             int     `json:"BlPresentFlag"`
	DvBlSignalCompatibilityID int     `json:"DvBlSignalCompatibilityId"`
	Hdr10PlusPresentFlag      bool    `json:"Hdr10PlusPresentFlag"`
}

type itemsResponse struct {
	Items            []Item `json:"Items"`
	TotalRecordCount int    `json:"TotalRecordCount"`
}

const listFields = "MediaSources,ProductionYear,DateCreated"

// Movies lists all movies, optionally filtered by a search term.
func (c *Client) Movies(ctx context.Context, search string) ([]Item, error) {
	q := url.Values{
		"IncludeItemTypes": {"Movie"},
		"Recursive":        {"true"},
		"SortBy":           {"SortName"},
		"Fields":           {listFields},
		"EnableImageTypes": {"Primary"},
	}
	if search != "" {
		q.Set("searchTerm", search)
	}
	var r itemsResponse
	if err := c.do(ctx, "/Items", q, &r); err != nil {
		return nil, err
	}
	return r.Items, nil
}

// Series lists all series, optionally filtered by a search term.
func (c *Client) Series(ctx context.Context, search string) ([]Item, error) {
	q := url.Values{
		"IncludeItemTypes": {"Series"},
		"Recursive":        {"true"},
		"SortBy":           {"SortName"},
		"Fields":           {"ProductionYear,DateCreated,RecursiveItemCount,ChildCount"},
		"EnableImageTypes": {"Primary"},
	}
	if search != "" {
		q.Set("searchTerm", search)
	}
	var r itemsResponse
	if err := c.do(ctx, "/Items", q, &r); err != nil {
		return nil, err
	}
	return r.Items, nil
}

// Episodes lists every episode of a series with media info.
func (c *Client) Episodes(ctx context.Context, seriesID string) ([]Item, error) {
	q := url.Values{
		"Fields": {"MediaSources,Chapters"},
	}
	var r itemsResponse
	if err := c.do(ctx, "/Shows/"+url.PathEscape(seriesID)+"/Episodes", q, &r); err != nil {
		return nil, err
	}
	return r.Items, nil
}

// Items fetches full details for the given ids. Missing ids are simply absent
// from the result.
// itemsBatch is how many ids one /Items request carries. Every id adds about
// 33 characters to the URL, and Jellyfin's web server refuses request lines
// over 8 KB: all episodes of a long-running show would not fit in one request.
const itemsBatch = 100

// Items fetches the given items, in batches of itemsBatch. No ids, no items
// (an empty Ids filter would return the whole library).
func (c *Client) Items(ctx context.Context, ids ...string) ([]Item, error) {
	var out []Item
	for len(ids) > 0 {
		n := min(len(ids), itemsBatch)
		q := url.Values{
			"Ids":    {strings.Join(ids[:n], ",")},
			"Fields": {"MediaSources,ProductionLocations,Chapters,OriginalTitle,DateCreated"},
		}
		var r itemsResponse
		if err := c.do(ctx, "/Items", q, &r); err != nil {
			return nil, err
		}
		out = append(out, r.Items...)
		ids = ids[n:]
	}
	return out, nil
}

// Item fetches one item or returns ErrNotFound.
func (c *Client) Item(ctx context.Context, id string) (*Item, error) {
	items, err := c.Items(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, ErrNotFound
}

// Image streams an image of an item. The caller must close the body.
func (c *Client) Image(ctx context.Context, itemID, imageType string, maxWidth, maxHeight int) (*http.Response, error) {
	q := url.Values{"quality": {"90"}}
	if maxWidth > 0 {
		q.Set("maxWidth", strconv.Itoa(maxWidth))
	}
	if maxHeight > 0 {
		q.Set("maxHeight", strconv.Itoa(maxHeight))
	}
	u := fmt.Sprintf("%s/Items/%s/Images/%s?%s", c.baseURL, url.PathEscape(itemID), url.PathEscape(imageType), q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.authHeader())
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("image HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// LibraryFolders returns the folders of the Jellyfin libraries that can hold
// movies or series, as paths on the Jellyfin side (inside its container).
// Other libraries (music, books, the built-in Collections folder under
// /config) are skipped.
func (c *Client) LibraryFolders(ctx context.Context) ([]string, error) {
	var libs []struct {
		Name           string   `json:"Name"`
		CollectionType string   `json:"CollectionType"`
		Locations      []string `json:"Locations"`
	}
	if err := c.do(ctx, "/Library/VirtualFolders", nil, &libs); err != nil {
		return nil, err
	}
	var out []string
	for _, l := range libs {
		switch strings.ToLower(l.CollectionType) {
		case "movies", "tvshows", "", "mixed":
			out = append(out, l.Locations...)
		}
	}
	return out, nil
}
