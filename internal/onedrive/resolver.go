package onedrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultDriveAPIBase       = "https://api.onedrive.com/v1.0/drives/"
	defaultPersonalAPIBase    = "https://my.microsoftpersonalcontent.com/_api/v2.0/shares/"
	defaultPersonalDrivesBase = "https://my.microsoftpersonalcontent.com/_api/v2.0/drives/"
	defaultBadgerTokenURL     = "https://api-badgerp.svc.ms/v1.0/token"

	// Public OneDrive web client identifiers used for anonymous Badger token exchange.
	badgerAppID   = "1141147648"
	badgerAppUUID = "5cbed6ac-a083-4e14-b191-b4ba07653de2"
)

// ShareParams holds the OneDrive sharing parameters extracted from a resolved URL.
type ShareParams struct {
	CID     string
	ResID   string
	AuthKey string
	Redeem  string
}

// Result contains the resolved direct download metadata for a shared OneDrive URL.
type Result struct {
	InputURL    string `json:"input_url"`
	FinalURL    string `json:"final_url,omitempty"`
	APIURL      string `json:"api_url,omitempty"`
	FileName    string `json:"name,omitempty"`
	DownloadURL string `json:"download_url"`
}

// Resolver resolves OneDrive share links into direct download URLs using public APIs.
type Resolver struct {
	HTTPClient         *http.Client
	DriveAPIBase       string
	PersonalAPIBase    string
	PersonalDrivesBase string
	BadgerTokenURL     string
}

type driveItemPayload struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	DownloadURL     string          `json:"@content.downloadUrl"`
	Folder          json.RawMessage `json:"folder"`
	ParentReference struct {
		DriveID string `json:"driveId"`
	} `json:"parentReference"`
}

// NewResolver creates a Resolver configured with default Microsoft endpoints.
func NewResolver(timeout time.Duration) *Resolver {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Resolver{
		HTTPClient:         &http.Client{Timeout: timeout},
		DriveAPIBase:       defaultDriveAPIBase,
		PersonalAPIBase:    defaultPersonalAPIBase,
		PersonalDrivesBase: defaultPersonalDrivesBase,
		BadgerTokenURL:     defaultBadgerTokenURL,
	}
}

// ValidateURL parses and checks whether rawURL is a supported OneDrive share link.
func ValidateURL(rawURL string) (*url.URL, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, errors.New("empty URL")
	}

	u, err := url.Parse(rawURL)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid URL: %q", rawURL)
	}

	host := strings.ToLower(u.Hostname())
	if host != "1drv.ms" && host != "onedrive.live.com" {
		return nil, fmt.Errorf("unsupported host %q (expected 1drv.ms or onedrive.live.com)", u.Hostname())
	}

	return u, nil
}

// ParseShareParams extracts OneDrive sharing parameters from the final redirected URL.
func ParseShareParams(u *url.URL) (ShareParams, error) {
	if u == nil {
		return ShareParams{}, errors.New("nil URL")
	}

	q := u.Query()
	p := ShareParams{
		CID:     q.Get("cid"),
		ResID:   q.Get("resid"),
		AuthKey: q.Get("authkey"),
		Redeem:  q.Get("redeem"),
	}

	if p.ResID == "" {
		if idParam := q.Get("id"); strings.Contains(idParam, "!") {
			p.ResID = idParam
		}
	}

	if p.CID == "" && strings.Contains(p.ResID, "!") {
		p.CID = strings.SplitN(p.ResID, "!", 2)[0]
	}

	if p.Redeem == "" && (p.CID == "" || p.ResID == "") {
		return p, errors.New("could not extract OneDrive share parameters (redeem or cid/resid) from URL")
	}

	return p, nil
}

// Resolve converts a OneDrive share link into a direct download link.
func (r *Resolver) Resolve(ctx context.Context, rawURL string) (Result, error) {
	return r.ResolvePath(ctx, rawURL, "")
}

// ResolvePath converts a OneDrive share link into a direct download link.
// When relPath is non-empty, it addresses a file relative to a shared folder.
func (r *Resolver) ResolvePath(ctx context.Context, rawURL, relPath string) (Result, error) {
	initialURL, err := ValidateURL(rawURL)
	if err != nil {
		return Result{}, err
	}

	encodedPath, err := encodeRelativePath(relPath)
	if err != nil {
		return Result{}, err
	}

	finalURL, err := r.followRedirects(ctx, initialURL)
	if err != nil {
		return Result{}, fmt.Errorf("follow redirects: %w", err)
	}

	params, err := ParseShareParams(finalURL)
	if err != nil {
		return Result{}, err
	}

	var (
		token   string
		apiURL  string
		payload driveItemPayload
	)

	if params.Redeem != "" {
		token, err = r.acquireBadgerToken(ctx)
		if err != nil {
			return Result{}, fmt.Errorf("acquire badger token: %w", err)
		}

		apiURL, err = r.buildAPIURL(params, "")
		if err != nil {
			return Result{}, err
		}

		payload, err = r.fetchDriveItem(ctx, apiURL, token)
		if err != nil {
			return Result{}, err
		}

		if encodedPath != "" {
			driveID := payload.ParentReference.DriveID
			if driveID == "" || payload.ID == "" {
				return Result{}, errors.New("shared folder metadata missing driveId or item id")
			}
			apiURL, err = r.buildPersonalDrivePathURL(driveID, payload.ID, encodedPath)
			if err != nil {
				return Result{}, err
			}
			payload, err = r.fetchDriveItem(ctx, apiURL, token)
			if err != nil {
				return Result{}, err
			}
		}
	} else {
		apiURL, err = r.buildAPIURL(params, encodedPath)
		if err != nil {
			return Result{}, err
		}

		payload, err = r.fetchDriveItem(ctx, apiURL, "")
		if err != nil {
			return Result{}, err
		}
	}

	if payload.DownloadURL == "" {
		if len(payload.Folder) > 0 {
			if encodedPath == "" {
				return Result{}, errors.New("shared link points to a folder; specify a file with -p/-path")
			}
			return Result{}, fmt.Errorf("path %q points to a folder, not a file", strings.TrimSpace(relPath))
		}
		return Result{}, errors.New("API response missing @content.downloadUrl")
	}

	return Result{
		InputURL:    rawURL,
		FinalURL:    finalURL.String(),
		APIURL:      apiURL,
		FileName:    payload.Name,
		DownloadURL: payload.DownloadURL,
	}, nil
}

func (r *Resolver) fetchDriveItem(ctx context.Context, apiURL, badgerToken string) (driveItemPayload, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return driveItemPayload{}, fmt.Errorf("create API request: %w", err)
	}
	if badgerToken != "" {
		req.Header.Set("Authorization", "Badger "+badgerToken)
		req.Header.Set("Prefer", "autoredeem")
	}

	resp, err := r.httpClient().Do(req)
	if err != nil {
		return driveItemPayload{}, fmt.Errorf("request OneDrive API: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return driveItemPayload{}, fmt.Errorf("OneDrive API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	var payload driveItemPayload
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return driveItemPayload{}, fmt.Errorf("decode OneDrive API response: %w", err)
	}
	return payload, nil
}

func (r *Resolver) httpClient() *http.Client {
	if r.HTTPClient != nil {
		return r.HTTPClient
	}
	return http.DefaultClient
}

func (r *Resolver) followRedirects(ctx context.Context, target *url.URL) (*url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}

	resp, err := r.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.Request != nil && resp.Request.URL != nil {
		return resp.Request.URL, nil
	}
	return target, nil
}

func (r *Resolver) buildAPIURL(p ShareParams, encodedRelPath string) (string, error) {
	if p.Redeem != "" {
		base := r.PersonalAPIBase
		if base == "" {
			base = defaultPersonalAPIBase
		}
		if !strings.HasSuffix(base, "/") {
			base += "/"
		}
		return base + "u!" + url.PathEscape(p.Redeem) + "/driveitem", nil
	}

	base := r.DriveAPIBase
	if base == "" {
		base = defaultDriveAPIBase
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}

	raw := base + url.PathEscape(p.CID) + "/items/" + url.PathEscape(p.ResID)
	if encodedRelPath != "" {
		raw += ":/" + encodedRelPath + ":"
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("build drive API URL: %w", err)
	}
	if p.AuthKey != "" {
		q := u.Query()
		q.Set("authkey", p.AuthKey)
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func (r *Resolver) buildPersonalDrivePathURL(driveID, itemID, encodedRelPath string) (string, error) {
	base := r.PersonalDrivesBase
	if base == "" {
		base = defaultPersonalDrivesBase
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	return base + url.PathEscape(driveID) + "/items/" + url.PathEscape(itemID) + ":/" + encodedRelPath + ":", nil
}

func encodeRelativePath(relPath string) (string, error) {
	trimmed := strings.TrimSpace(relPath)
	if trimmed == "" {
		return "", nil
	}
	trimmed = strings.ReplaceAll(trimmed, "\\", "/")
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return "", errors.New("invalid relative path")
	}

	rawSegments := strings.Split(trimmed, "/")
	encoded := make([]string, 0, len(rawSegments))
	for _, seg := range rawSegments {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			return "", fmt.Errorf("invalid relative path %q: parent traversal is not allowed", relPath)
		}
		encoded = append(encoded, url.PathEscape(seg))
	}
	if len(encoded) == 0 {
		return "", errors.New("invalid relative path")
	}
	return strings.Join(encoded, "/"), nil
}

func (r *Resolver) acquireBadgerToken(ctx context.Context) (string, error) {
	endpoint := r.BadgerTokenURL
	if endpoint == "" {
		endpoint = defaultBadgerTokenURL
	}

	body, err := json.Marshal(struct {
		AppID string `json:"appId"`
	}{AppID: badgerAppUUID})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("AppId", badgerAppID)

	resp, err := r.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("Badger token endpoint returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	var tokenResp struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return "", fmt.Errorf("decode Badger token response: %w", err)
	}
	if tokenResp.Token == "" {
		return "", errors.New("Badger token response missing token field")
	}
	return tokenResp.Token, nil
}
