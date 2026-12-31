package rulesource

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	DefaultReleaseListURL  = "https://api.github.com/repos/dualface/kander/releases?per_page=100"
	MaxReleaseListBytes    = int64(8 << 20)
	MaxPackageBytes        = rulespack.MaxArchiveSize
	MaxRedirects           = 5
	DefaultListTimeout     = 15 * time.Second
	DefaultDownloadTimeout = 2 * time.Minute
)

var (
	ErrOversized     = errors.New("response exceeds size limit")
	ErrUntrustedHost = errors.New("response came from an untrusted host")
)

func IsAllowedHost(u *url.URL) bool {
	if u == nil || u.Scheme != "https" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.github.com", "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return true
	default:
		return false
	}
}

func NewHTTPClient(timeout time.Duration, hostAllowed func(*url.URL) bool) *http.Client {
	if hostAllowed == nil {
		hostAllowed = IsAllowedHost
	}
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects || !hostAllowed(req.URL) {
				return ErrUntrustedHost
			}
			return nil
		},
	}
}

type FetchOptions struct {
	Client           *http.Client
	HostAllowed      func(*url.URL) bool
	Accept           string
	ETag             string
	UserAgent        string
	Limit            int64
	AllowNotModified bool
}

type FetchResult struct {
	StatusCode  int
	NotModified bool
	ETag        string
	Body        []byte
}

func Fetch(ctx context.Context, address string, opts FetchOptions) (FetchResult, error) {
	hostAllowed := opts.HostAllowed
	if hostAllowed == nil {
		hostAllowed = IsAllowedHost
	}
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil || !hostAllowed(parsed) {
		return FetchResult{}, ErrUntrustedHost
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return FetchResult{}, err
	}
	if opts.Accept != "" {
		req.Header.Set("Accept", opts.Accept)
	}
	if opts.ETag != "" {
		req.Header.Set("If-None-Match", opts.ETag)
	}
	req.Header.Set("User-Agent", cmp.Or(opts.UserAgent, "kander/"+version.String()))
	httpClient := opts.Client
	if httpClient == nil {
		httpClient = NewHTTPClient(DefaultListTimeout, hostAllowed)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		var requestError *url.Error
		if errors.As(err, &requestError) {
			err = requestError.Err
		}
		return FetchResult{}, err
	}
	defer resp.Body.Close()
	if resp.Request == nil || !hostAllowed(resp.Request.URL) {
		return FetchResult{}, ErrUntrustedHost
	}
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	if opts.AllowNotModified && resp.StatusCode == http.StatusNotModified {
		return FetchResult{
			StatusCode:  http.StatusNotModified,
			NotModified: true,
			ETag:        cmp.Or(etag, opts.ETag),
		}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return FetchResult{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if opts.Limit > 0 && resp.ContentLength > opts.Limit {
		return FetchResult{}, ErrOversized
	}
	var reader io.Reader = resp.Body
	if opts.Limit > 0 {
		reader = io.LimitReader(resp.Body, opts.Limit+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return FetchResult{}, err
	}
	if opts.Limit > 0 && int64(len(data)) > opts.Limit {
		return FetchResult{}, ErrOversized
	}
	return FetchResult{
		StatusCode: http.StatusOK,
		ETag:       etag,
		Body:       data,
	}, nil
}

type Asset struct {
	Name         string `json:"name"`
	RulesVersion string `json:"rules_version"`
	Revision     int    `json:"revision"`
	DownloadURL  string `json:"download_url"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	Prerelease   bool   `json:"prerelease,omitzero"`
}

type ReleaseListResult struct {
	NotModified bool
	ETag        string
	Assets      []Asset
}

func ParseDigest(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	hexPart, ok := strings.CutPrefix(trimmed, "sha256:")
	if !ok {
		return "", false
	}
	hexPart = strings.ToLower(strings.TrimSpace(hexPart))
	if !rulespack.IsValidSHA256(hexPart) {
		return "", false
	}
	return hexPart, true
}

func isPrereleaseRulesVersion(v string) bool {
	base, _, _ := strings.Cut(v, "+")
	return strings.Contains(base, "-")
}

type releaseAssetWire struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
}

type releaseWire struct {
	TagName    *string            `json:"tag_name"`
	Draft      *bool              `json:"draft"`
	Prerelease *bool              `json:"prerelease"`
	Assets     []releaseAssetWire `json:"assets"`
}

func ParseReleases(body []byte) ([]Asset, error) {
	var releases []*releaseWire
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, fmt.Errorf("decode release list: %w", err)
	}
	if releases == nil {
		return nil, errors.New("decode release list: not a JSON array")
	}
	byName := map[string]Asset{}
	for i, release := range releases {
		if release == nil || release.TagName == nil || *release.TagName == "" || release.Draft == nil {
			return nil, fmt.Errorf("decode release list: item %d lacks tag_name or draft", i)
		}
		if *release.Draft {
			continue
		}
		releasePre := release.Prerelease != nil && *release.Prerelease
		for _, rawAsset := range release.Assets {
			rulesVer, rev, ok := rulespack.ParseAssetName(rawAsset.Name)
			if !ok {
				continue
			}
			sha, _ := ParseDigest(rawAsset.Digest)
			item := Asset{
				Name:         rawAsset.Name,
				RulesVersion: rulesVer,
				Revision:     rev,
				DownloadURL:  strings.TrimSpace(rawAsset.BrowserDownloadURL),
				Size:         rawAsset.Size,
				SHA256:       sha,
				Prerelease:   releasePre || isPrereleaseRulesVersion(rulesVer),
			}
			if prev, exists := byName[item.Name]; exists && prev.SHA256 != "" {
				continue
			}
			byName[item.Name] = item
		}
	}
	assets := make([]Asset, 0, len(byName))
	for _, a := range byName {
		assets = append(assets, a)
	}
	slices.SortFunc(assets, func(a, b Asset) int {
		if c := rulespack.CompareVersions(b.RulesVersion, b.Revision, a.RulesVersion, a.Revision); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return assets, nil
}

type Client struct {
	ReleaseListURL  string
	ListClient      *http.Client
	DownloadClient  *http.Client
	HostAllowed     func(*url.URL) bool
	UserAgent       string
	MaxListBytes    int64
	MaxPackageBytes int64
}

func (c *Client) FetchReleases(ctx context.Context, etag string) (ReleaseListResult, error) {
	listURL := cmp.Or(c.ReleaseListURL, DefaultReleaseListURL)
	hostAllowed := c.HostAllowed
	if hostAllowed == nil {
		hostAllowed = IsAllowedHost
	}
	httpClient := c.ListClient
	if httpClient == nil {
		httpClient = NewHTTPClient(DefaultListTimeout, hostAllowed)
	}
	limit := c.MaxListBytes
	if limit <= 0 {
		limit = MaxReleaseListBytes
	}
	reqCtx, cancel := context.WithTimeout(ctx, DefaultListTimeout)
	defer cancel()
	res, err := Fetch(reqCtx, listURL, FetchOptions{
		Client:           httpClient,
		HostAllowed:      hostAllowed,
		Accept:           "application/vnd.github+json",
		ETag:             etag,
		UserAgent:        c.UserAgent,
		Limit:            limit,
		AllowNotModified: true,
	})
	if err != nil {
		return ReleaseListResult{}, fmt.Errorf("fetch release list: %w", err)
	}
	if res.NotModified {
		return ReleaseListResult{NotModified: true, ETag: res.ETag}, nil
	}
	assets, err := ParseReleases(res.Body)
	if err != nil {
		return ReleaseListResult{}, err
	}
	return ReleaseListResult{
		ETag:   res.ETag,
		Assets: assets,
	}, nil
}

func (c *Client) DownloadAsset(ctx context.Context, asset Asset) ([]byte, error) {
	if strings.TrimSpace(asset.DownloadURL) == "" {
		return nil, fmt.Errorf("rules package %s has no download URL", asset.Name)
	}
	limit := c.MaxPackageBytes
	if limit <= 0 {
		limit = MaxPackageBytes
	}
	if asset.Size > limit {
		return nil, fmt.Errorf("download rules package %s: %w", asset.Name, ErrOversized)
	}
	hostAllowed := c.HostAllowed
	if hostAllowed == nil {
		hostAllowed = IsAllowedHost
	}
	httpClient := c.DownloadClient
	if httpClient == nil {
		httpClient = NewHTTPClient(DefaultDownloadTimeout, hostAllowed)
	}
	reqCtx, cancel := context.WithTimeout(ctx, DefaultDownloadTimeout)
	defer cancel()
	res, err := Fetch(reqCtx, asset.DownloadURL, FetchOptions{
		Client:      httpClient,
		HostAllowed: hostAllowed,
		UserAgent:   c.UserAgent,
		Limit:       limit,
	})
	if err != nil {
		return nil, fmt.Errorf("download rules package %s: %w", asset.Name, err)
	}
	return res.Body, nil
}
