package onedrive

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestValidateURL(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "valid 1drv.ms", input: "https://1drv.ms/u/s!abc123", wantErr: false},
		{name: "valid uppercase host", input: "https://1DRV.MS/u/s!abc123", wantErr: false},
		{name: "valid onedrive.live.com", input: "https://onedrive.live.com/?cid=123&id=123!456", wantErr: false},
		{name: "empty", input: "   ", wantErr: true},
		{name: "not a url", input: "not-a-url", wantErr: true},
		{name: "unsupported scheme", input: "ftp://1drv.ms/u/s!abc", wantErr: true},
		{name: "unsupported host", input: "https://example.com/file", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateURL(tc.input)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateURL(%q) error = %v, wantErr %v", tc.input, err, tc.wantErr)
			}
		})
	}
}

func TestParseShareParams(t *testing.T) {
	tests := []struct {
		name    string
		rawURL  string
		want    ShareParams
		wantErr bool
	}{
		{
			name:   "redeem link",
			rawURL: "https://onedrive.live.com/?redeem=aHR0cHM6Ly8xZHJ2Lm1z",
			want:   ShareParams{Redeem: "aHR0cHM6Ly8xZHJ2Lm1z"},
		},
		{
			name:   "resid and authkey derives cid",
			rawURL: "https://onedrive.live.com/?resid=ABC123!999&authkey=!secret",
			want:   ShareParams{CID: "ABC123", ResID: "ABC123!999", AuthKey: "!secret"},
		},
		{
			name:   "id fallback derives resid and cid",
			rawURL: "https://onedrive.live.com/?id=CID42!101",
			want:   ShareParams{CID: "CID42", ResID: "CID42!101"},
		},
		{
			name:    "missing parameters",
			rawURL:  "https://onedrive.live.com/?foo=bar",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.rawURL)
			if err != nil {
				t.Fatalf("parse url: %v", err)
			}
			got, err := ParseShareParams(u)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseShareParams() error = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Fatalf("ParseShareParams() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestResolveRedeemFlow(t *testing.T) {
	var badgerCalled, shareAPICalled bool

	mux := http.NewServeMux()
	mux.HandleFunc("/short", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/landing?redeem=TESTREDEEM", http.StatusFound)
	})
	mux.HandleFunc("/landing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/v1.0/token", func(w http.ResponseWriter, r *http.Request) {
		badgerCalled = true
		if r.Method != http.MethodPost {
			t.Errorf("badger method = %s, want POST", r.Method)
		}
		if r.Header.Get("AppId") != badgerAppID {
			t.Errorf("AppId header = %q, want %q", r.Header.Get("AppId"), badgerAppID)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "mock-badger-token"})
	})
	mux.HandleFunc("/_api/v2.0/shares/u!TESTREDEEM/driveitem", func(w http.ResponseWriter, r *http.Request) {
		shareAPICalled = true
		if got := r.Header.Get("Authorization"); got != "Badger mock-badger-token" {
			t.Errorf("Authorization = %q, want Badger token", got)
		}
		if got := r.Header.Get("Prefer"); got != "autoredeem" {
			t.Errorf("Prefer = %q, want autoredeem", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"name":                 "demo.zip",
			"@content.downloadUrl": "https://download.example.com/demo.zip",
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	resolver := &Resolver{
		HTTPClient:      rewriteHostClient(srv),
		DriveAPIBase:    srv.URL + "/v1.0/drives/",
		PersonalAPIBase: srv.URL + "/_api/v2.0/shares/",
		BadgerTokenURL:  srv.URL + "/v1.0/token",
	}

	res, err := resolver.Resolve(context.Background(), "https://1drv.ms/short")
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}
	if !badgerCalled || !shareAPICalled {
		t.Fatalf("expected badgerCalled=%v shareAPICalled=%v to both be true", badgerCalled, shareAPICalled)
	}
	if res.FileName != "demo.zip" || res.DownloadURL != "https://download.example.com/demo.zip" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestResolveLegacyDriveFlow(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/legacy", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/landing?resid=CID1!ITEM2&authkey=!KEY", http.StatusFound)
	})
	mux.HandleFunc("/landing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/v1.0/drives/CID1/items/CID1!ITEM2", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("authkey"); got != "!KEY" {
			t.Errorf("authkey = %q, want !KEY", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"name":                 "report.pdf",
			"@content.downloadUrl": "https://download.example.com/report.pdf",
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	resolver := &Resolver{
		HTTPClient:      rewriteHostClient(srv),
		DriveAPIBase:    srv.URL + "/v1.0/drives/",
		PersonalAPIBase: srv.URL + "/_api/v2.0/shares/",
		BadgerTokenURL:  srv.URL + "/v1.0/token",
	}

	res, err := resolver.Resolve(context.Background(), "https://1drv.ms/legacy")
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}
	if res.FileName != "report.pdf" || res.DownloadURL != "https://download.example.com/report.pdf" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestResolveMissingDownloadURL(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/landing?resid=CID1!ITEM2", http.StatusFound)
	})
	mux.HandleFunc("/landing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/v1.0/drives/CID1/items/CID1!ITEM2", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"name": "no-download.bin"})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	resolver := &Resolver{
		HTTPClient:   rewriteHostClient(srv),
		DriveAPIBase: srv.URL + "/v1.0/drives/",
	}

	_, err := resolver.Resolve(context.Background(), "https://1drv.ms/bad")
	if err == nil || !strings.Contains(err.Error(), "@content.downloadUrl") {
		t.Fatalf("expected missing @content.downloadUrl error, got: %v", err)
	}
}

// rewriteHostClient routes 1drv.ms test requests to the local httptest.Server.
func rewriteHostClient(srv *httptest.Server) *http.Client {
	srvURL, _ := url.Parse(srv.URL)
	base := srv.Client().Transport
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cloned := req.Clone(req.Context())
			if strings.EqualFold(cloned.URL.Hostname(), "1drv.ms") {
				cloned.URL.Scheme = srvURL.Scheme
				cloned.URL.Host = srvURL.Host
			}
			return base.RoundTrip(cloned)
		}),
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
