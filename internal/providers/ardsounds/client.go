package ardsounds

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"mupibox/internal/artwork"
)

const (
	graphQLEndpoint = "https://api.ardaudiothek.de/graphql"
	maxBodyBytes    = 8 << 20
	showItemLimit   = 100
)

var (
	showURNRE    = regexp.MustCompile(`(?i)urn:ard:show:[a-f0-9]{16}`)
	episodeURNRE = regexp.MustCompile(`(?i)urn:ard:(?:episode|section|extra):[a-f0-9]{16}`)
)

type Audio struct {
	URL              string `json:"url"`
	DistributionType string `json:"distribution_type,omitempty"`
	Bitrate          int    `json:"bitrate,omitempty"`
	Codec            string `json:"codec,omitempty"`
}

type Episode struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	Description     string    `json:"description,omitempty"`
	Cover           string    `json:"cover,omitempty"`
	Publisher       string    `json:"publisher,omitempty"`
	Published       time.Time `json:"published,omitempty"`
	DurationSec     int64     `json:"duration_seconds,omitempty"`
	DownloadAllowed bool      `json:"download_allowed,omitempty"`
	DownloadURL     string    `json:"download_url,omitempty"`
	DownloadMIME    string    `json:"download_mime,omitempty"`
}

type Show struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Cover       string    `json:"cover,omitempty"`
	Episodes    []Episode `json:"episodes"`
	Complete    bool      `json:"complete"`
	FetchedAt   time.Time `json:"fetched_at"`
}

type SearchResult struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
	Cover        string `json:"cover,omitempty"`
	Publisher    string `json:"publisher,omitempty"`
	EpisodeCount int    `json:"episode_count,omitempty"`
}

type Playback struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	ShowRef         string `json:"show_ref,omitempty"`
	ShowTitle       string `json:"show_title,omitempty"`
	Publisher       string `json:"publisher,omitempty"`
	Description     string `json:"description,omitempty"`
	Cover           string `json:"cover,omitempty"`
	DurationSec     int64  `json:"duration_seconds,omitempty"`
	StreamURL       string `json:"stream_url"`
	Codec           string `json:"codec,omitempty"`
	Bitrate         int    `json:"bitrate,omitempty"`
	DownloadAllowed bool   `json:"download_allowed,omitempty"`
	DownloadURL     string `json:"download_url,omitempty"`
	DownloadMIME    string `json:"download_mime,omitempty"`
}

type DownloadAsset struct {
	URL           string `json:"url"`
	DownloadURL   string `json:"downloadUrl"`
	AllowDownload bool   `json:"allowDownload"`
	MIMEType      string `json:"mimeType"`
}

type Client struct {
	HTTP     *http.Client
	Endpoint string

	mu    sync.RWMutex
	shows map[string]Show
}

func NewClient() *Client {
	return &Client{
		HTTP:     artwork.NewSafeClient(artwork.DisallowLocalAndPrivate, 10*time.Second),
		Endpoint: graphQLEndpoint,
		shows:    map[string]Show{},
	}
}

func NewClientWithHTTP(client *http.Client) *Client {
	return &Client{HTTP: client, Endpoint: graphQLEndpoint, shows: map[string]Show{}}
}

func ParseShowReference(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("ARD Sounds show reference is required")
	}
	if match := showURNRE.FindString(raw); match != "" && strings.EqualFold(match, raw) {
		return strings.ToLower(match), nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("ARD Sounds reference must be a show URL or urn:ard:show ID")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != "ardsounds.de" && host != "www.ardsounds.de" &&
		host != "ardaudiothek.de" && host != "www.ardaudiothek.de" {
		return "", errors.New("ARD Sounds URL must use ardsounds.de or ardaudiothek.de")
	}
	path, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		path = u.Path
	}
	if match := showURNRE.FindString(path); match != "" {
		return strings.ToLower(match), nil
	}
	return "", errors.New("ARD Sounds URL contains no urn:ard:show ID")
}

func parseEpisodeID(raw string) string {
	if match := episodeURNRE.FindString(raw); match != "" {
		return strings.ToLower(match)
	}
	return ""
}

func imageURL(raw string, width int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if width <= 0 {
		width = 640
	}
	return strings.ReplaceAll(raw, "{width}", fmt.Sprint(width))
}

func normalizeAudioURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	return raw
}

func downloadableAsset(assets []DownloadAsset) (string, string, bool) {
	for _, asset := range assets {
		if !asset.AllowDownload {
			continue
		}
		raw := normalizeAudioURL(asset.DownloadURL)
		parsed, err := url.Parse(raw)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
			continue
		}
		return raw, strings.TrimSpace(asset.MIMEType), true
	}
	return "", "", false
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// HTTP errors retain their status so we only retry genuinely transient
// failures, never permanent authorization, validation or missing-show errors.
type transientHTTPStatus int

func (s transientHTTPStatus) Error() string {
	return fmt.Sprintf("ARD Sounds returned HTTP %d", int(s))
}

func retryableARDSoundsFailure(err error) bool {
	if err == nil {
		return false
	}
	var status transientHTTPStatus
	if errors.As(err, &status) {
		return int(status) == 429 || int(status) == 500 || int(status) == 502 || int(status) == 503 || int(status) == 504
	}
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, io.ErrUnexpectedEOF)
}

type graphQLError struct {
	Message string `json:"message"`
}

type graphQLResponse[T any] struct {
	Data   T              `json:"data"`
	Errors []graphQLError `json:"errors"`
}

func (c *Client) graphQL(ctx context.Context, query string, variables map[string]any, out any) error {
	if c == nil || c.HTTP == nil {
		return errors.New("ARD Sounds HTTP client is unavailable")
	}
	payload, err := json.Marshal(graphQLRequest{Query: query, Variables: variables})
	if err != nil {
		return err
	}
	endpoint := strings.TrimSpace(c.Endpoint)
	if endpoint == "" {
		endpoint = graphQLEndpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MuPiBox-NG/ARD-Sounds")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("ARD Sounds request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return transientHTTPStatus(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxBodyBytes {
		return errors.New("ARD Sounds response is too large")
	}
	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []graphQLError  `json:"errors"`
	}
	if err = json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("decode ARD Sounds response: %w", err)
	}
	if len(envelope.Errors) > 0 {
		return fmt.Errorf("ARD Sounds GraphQL: %s", envelope.Errors[0].Message)
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return errors.New("ARD Sounds returned no data")
	}
	if err = json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("decode ARD Sounds data: %w", err)
	}
	return nil
}

const (
	showPageSize    = 100
	maxShowEpisodes = 500
)

// FetchShowArtwork retrieves only lightweight metadata for a show cover,
// without loading hundreds of episodes or changing the playback cache.
func (c *Client) FetchShowArtwork(ctx context.Context, reference string) (string, string, error) {
	id, err := ParseShowReference(reference)
	if err != nil {
		return "", "", err
	}
	var data struct {
		Show *struct {
			Title string `json:"title"`
			Image struct {
				URL string `json:"url1X1"`
			} `json:"image"`
		} `json:"show"`
	}
	if err := c.graphQL(ctx, showArtworkQuery, map[string]any{"id": id}, &data); err != nil {
		return "", "", err
	}
	if data.Show == nil {
		return "", "", errors.New("ARD Sounds show was not found")
	}
	return strings.TrimSpace(data.Show.Title), imageURL(data.Show.Image.URL, 640), nil
}

const showArtworkQuery = `query($id: ID!) {
  show(id: $id) { title image { url1X1 } }
}`

const showQuery = `query($id: ID!, $offset: Int!, $count: Int!) {
  show(id: $id) {
    title
    description
    image { url1X1 }
    items(offset: $offset, first: $count, orderBy: PUBLISH_DATE_DESC, filter: { isPublished: { equalTo: true } }) {
      pageInfo { hasNextPage }
      nodes {
        id
        url
        title
        description
        duration
        startDate
        image { url1X1 }
        programSet { publicationService { organizationName } }
        audioList { href distributionType audioBitrate audioCodec }
        audios { url mimeType downloadUrl allowDownload }
      }
    }
  }
}`

const searchShowsQuery = `query($q: String!, $count: Int!) {
  programSets(
    first: $count
    orderBy: TITLE_ASC
    filter: {
      title: { includesInsensitive: $q }
      coreId: { isNull: false }
      numberOfElements: { greaterThan: 0 }
    }
  ) {
    nodes {
      coreId
      title
      synopsis
      numberOfElements
      image { url1X1 }
      publicationService { title organizationName }
    }
  }
}`

func (c *Client) SearchShows(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 3 {
		return nil, errors.New("ARD Sounds search requires at least 3 characters")
	}
	if len([]rune(query)) > 120 {
		return nil, errors.New("ARD Sounds search is too long")
	}
	if limit <= 0 {
		limit = 12
	}
	if limit > 25 {
		limit = 25
	}

	var data struct {
		ProgramSets struct {
			Nodes []struct {
				CoreID           string `json:"coreId"`
				Title            string `json:"title"`
				Synopsis         string `json:"synopsis"`
				NumberOfElements int    `json:"numberOfElements"`
				Image            struct {
					URL string `json:"url1X1"`
				} `json:"image"`
				PublicationService struct {
					Title            string `json:"title"`
					OrganizationName string `json:"organizationName"`
				} `json:"publicationService"`
			} `json:"nodes"`
		} `json:"programSets"`
	}
	if err := c.graphQL(ctx, searchShowsQuery, map[string]any{"q": query, "count": limit}, &data); err != nil {
		return nil, err
	}

	results := make([]SearchResult, 0, len(data.ProgramSets.Nodes))
	for _, node := range data.ProgramSets.Nodes {
		id, err := ParseShowReference(node.CoreID)
		if err != nil || strings.TrimSpace(node.Title) == "" {
			continue
		}
		publisher := strings.TrimSpace(node.PublicationService.OrganizationName)
		if publisher == "" {
			publisher = strings.TrimSpace(node.PublicationService.Title)
		}
		results = append(results, SearchResult{
			ID: id, Title: strings.TrimSpace(node.Title),
			Description:  strings.TrimSpace(node.Synopsis),
			Cover:        imageURL(node.Image.URL, 320),
			Publisher:    publisher,
			EpisodeCount: node.NumberOfElements,
		})
	}
	return results, nil
}

func (c *Client) PeekShow(reference string) (Show, bool) {
	id, err := ParseShowReference(reference)
	if err != nil {
		return Show{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	show, ok := c.shows[id]
	return show, ok
}

func (c *Client) PeekEpisode(episodeID string) (Episode, Show, bool) {
	episodeID = strings.ToLower(strings.TrimSpace(episodeID))
	if !episodeURNRE.MatchString(episodeID) {
		return Episode{}, Show{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, show := range c.shows {
		for _, episode := range show.Episodes {
			if strings.EqualFold(episode.ID, episodeID) {
				return episode, show, true
			}
		}
	}
	return Episode{}, Show{}, false
}

func (c *Client) FetchShow(ctx context.Context, reference string) (Show, error) {
	id, err := ParseShowReference(reference)
	if err != nil {
		return Show{}, err
	}
	type showData struct {
		Show *struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			Image       struct {
				URL string `json:"url1X1"`
			} `json:"image"`
			Items struct {
				PageInfo struct {
					HasNextPage bool `json:"hasNextPage"`
				} `json:"pageInfo"`
				Nodes []struct {
					ID          string `json:"id"`
					URL         string `json:"url"`
					Title       string `json:"title"`
					Description string `json:"description"`
					Duration    int64  `json:"duration"`
					StartDate   string `json:"startDate"`
					Image       struct {
						URL string `json:"url1X1"`
					} `json:"image"`
					ProgramSet struct {
						PublicationService struct {
							OrganizationName string `json:"organizationName"`
						} `json:"publicationService"`
					} `json:"programSet"`
					AudioList []struct {
						Href             string `json:"href"`
						DistributionType string `json:"distributionType"`
						AudioBitrate     int    `json:"audioBitrate"`
						AudioCodec       string `json:"audioCodec"`
					} `json:"audioList"`
					Audios []DownloadAsset `json:"audios"`
				} `json:"nodes"`
			} `json:"items"`
		} `json:"show"`
	}

	show := Show{ID: id, Episodes: []Episode{}, FetchedAt: time.Now().UTC()}
	offset := 0
	for offset < maxShowEpisodes {
		var data showData
		// ARD occasionally fails the first cold request but succeeds on
		// immediate retry. Keep a single bounded retry within the original
		// caller's timeout; do not retry invalid IDs or hard 4xx responses.
		for attempt := 0; attempt < 2; attempt++ {
			data = showData{}
			err = c.graphQL(ctx, showQuery, map[string]any{
				"id": id, "offset": offset, "count": showPageSize,
			}, &data)
			// A cold-cache upstream response may claim success while
			// temporarily returning an empty first page. Give this a
			// single retry rather than forcing the user to reopen it.
			if err == nil && data.Show != nil &&
				(offset != 0 || len(data.Show.Items.Nodes) > 0 || attempt == 1) {
				break
			}
			if err != nil && !retryableARDSoundsFailure(err) {
				return Show{}, err
			}
			if attempt == 1 {
				if err != nil {
					return Show{}, err
				}
				return Show{}, errors.New("ARD Sounds show was not found")
			}
			select {
			case <-ctx.Done():
				return Show{}, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
		if offset == 0 {
			show.Title = strings.TrimSpace(data.Show.Title)
			show.Description = strings.TrimSpace(data.Show.Description)
			show.Cover = imageURL(data.Show.Image.URL, 640)
		}
		for _, node := range data.Show.Items.Nodes {
			episodeID := parseEpisodeID(node.URL)
			if episodeID == "" || strings.TrimSpace(node.Title) == "" {
				continue
			}
			playable := false
			for _, audio := range node.AudioList {
				if u := normalizeAudioURL(audio.Href); strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
					playable = true
					break
				}
			}
			if !playable {
				continue
			}
			cover := imageURL(node.Image.URL, 640)
			if cover == "" {
				cover = show.Cover
			}
			downloadURL, downloadMIME, downloadAllowed := downloadableAsset(node.Audios)
			ep := Episode{
				ID: episodeID, Title: strings.TrimSpace(node.Title),
				Description: strings.TrimSpace(node.Description), Cover: cover,
				Publisher:       strings.TrimSpace(node.ProgramSet.PublicationService.OrganizationName),
				DurationSec:     node.Duration,
				DownloadAllowed: downloadAllowed,
				DownloadURL:     downloadURL,
				DownloadMIME:    downloadMIME,
			}
			ep.Published, _ = time.Parse(time.RFC3339, node.StartDate)
			show.Episodes = append(show.Episodes, ep)
		}
		pageCount := len(data.Show.Items.Nodes)
		offset += pageCount
		if !data.Show.Items.PageInfo.HasNextPage || pageCount == 0 {
			show.Complete = true
			break
		}
	}
	if show.Title == "" {
		show.Title = "ARD Sounds"
	}
	c.mu.Lock()
	c.shows[id] = show
	c.mu.Unlock()
	return show, nil
}

const itemQuery = `query($id: ID!) {
  item(id: $id) {
    title
    description
    duration
    image { url1X1 }
    show { coreId title }
    programSet { publicationService { organizationName } }
    audioList { href distributionType audioBitrate audioCodec }
    audios { url mimeType downloadUrl allowDownload }
  }
}`

func (c *Client) ResolveEpisode(ctx context.Context, episodeID string) (Playback, error) {
	episodeID = strings.TrimSpace(episodeID)
	if !episodeURNRE.MatchString(episodeID) {
		return Playback{}, errors.New("invalid ARD Sounds episode ID")
	}
	var data struct {
		Item *struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			Duration    int64  `json:"duration"`
			Image       struct {
				URL string `json:"url1X1"`
			} `json:"image"`
			Show struct {
				CoreID string `json:"coreId"`
				Title  string `json:"title"`
			} `json:"show"`
			ProgramSet struct {
				PublicationService struct {
					OrganizationName string `json:"organizationName"`
				} `json:"publicationService"`
			} `json:"programSet"`
			AudioList []struct {
				Href             string `json:"href"`
				DistributionType string `json:"distributionType"`
				AudioBitrate     int    `json:"audioBitrate"`
				AudioCodec       string `json:"audioCodec"`
			} `json:"audioList"`
			Audios []DownloadAsset `json:"audios"`
		} `json:"item"`
	}
	if err := c.graphQL(ctx, itemQuery, map[string]any{"id": episodeID}, &data); err != nil {
		return Playback{}, err
	}
	if data.Item == nil {
		return Playback{}, errors.New("ARD Sounds episode was not found")
	}
	type candidate struct {
		url, distribution, codec string
		bitrate                  int
	}
	candidates := make([]candidate, 0, len(data.Item.AudioList))
	for _, audio := range data.Item.AudioList {
		u := normalizeAudioURL(audio.Href)
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
			continue
		}
		candidates = append(candidates, candidate{
			url: u, distribution: strings.ToLower(audio.DistributionType),
			codec: audio.AudioCodec, bitrate: audio.AudioBitrate,
		})
	}
	if len(candidates) == 0 {
		return Playback{}, errors.New("ARD Sounds episode has no playable audio stream")
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		iOnDemand := candidates[i].distribution == "ondemand"
		jOnDemand := candidates[j].distribution == "ondemand"
		if iOnDemand != jOnDemand {
			return iOnDemand
		}
		return candidates[i].bitrate > candidates[j].bitrate
	})
	best := candidates[0]
	downloadURL, downloadMIME, downloadAllowed := downloadableAsset(data.Item.Audios)
	showRef, _ := ParseShowReference(strings.TrimSpace(data.Item.Show.CoreID))
	return Playback{
		ID: episodeID, Title: strings.TrimSpace(data.Item.Title),
		ShowRef:     showRef,
		ShowTitle:   strings.TrimSpace(data.Item.Show.Title),
		Publisher:   strings.TrimSpace(data.Item.ProgramSet.PublicationService.OrganizationName),
		Description: strings.TrimSpace(data.Item.Description),
		Cover:       imageURL(data.Item.Image.URL, 640), DurationSec: data.Item.Duration,
		StreamURL:       best.url,
		Codec:           best.codec,
		Bitrate:         best.bitrate,
		DownloadAllowed: downloadAllowed,
		DownloadURL:     downloadURL,
		DownloadMIME:    downloadMIME,
	}, nil
}
