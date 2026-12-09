package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/version"
)

// API is the client of claudeoffd /api/v1.
type API struct {
	Base  string // e.g. http://coff.lan
	Token string
	HTTP  *http.Client
}

// NewAPI returns a client with default timeouts (no overall timeout, for large uploads).
func NewAPI(base, token string) *API {
	return &API{
		Base:  strings.TrimRight(base, "/"),
		Token: token,
		HTTP:  &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 2 * time.Minute, Proxy: nil}},
	}
}

// APIError is the server's error response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("server error (%d): %s", e.Status, e.Message) }

func (a *API) do(ctx context.Context, method, path string, body io.Reader, contentType string, out any) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.Base+path, body)
	if err != nil {
		return nil, err
	}
	if a.Token != "" {
		req.Header.Set("Authorization", "Bearer "+a.Token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("X-Claudeoff-OS", runtime.GOOS)
	req.Header.Set("X-Claudeoff-Arch", runtime.GOARCH)
	req.Header.Set("X-Claudeoff-Version", version.Version)
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the server is not reachable (%s): %w\n  Are you on the same network as the server? Is the address right? `claudeoff doctor` checks the connection step by step.", a.Base, err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		var e protocol.Error
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		if json.Unmarshal(b, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(b))
		}
		if resp.StatusCode == http.StatusUnauthorized && a.Token != "" {
			e.Error += "\n  This machine's token was revoked or is wrong. Register the machine again: claudeoff enroll " + a.Base
		}
		return nil, &APIError{Status: resp.StatusCode, Message: e.Error}
	}
	if out == nil {
		return resp, nil
	}
	defer resp.Body.Close()
	return resp, json.NewDecoder(resp.Body).Decode(out)
}

// Health returns the server version (without a token).
func (a *API) Health(ctx context.Context) (protocol.Health, error) {
	var h protocol.Health
	_, err := a.do(ctx, "GET", "/api/v1/health", nil, "", &h)
	if err == nil && h.APIVersion != protocol.APIVersion {
		err = fmt.Errorf("incompatible server: API v%d, the CLI expects v%d (update the older one)", h.APIVersion, protocol.APIVersion)
	}
	return h, err
}

// Enroll registers this machine on the server (no token needed) and returns the new token.
func (a *API) Enroll(ctx context.Context, name, code string) (protocol.EnrollResponse, error) {
	body, err := json.Marshal(protocol.EnrollRequest{Name: name, Code: code})
	if err != nil {
		return protocol.EnrollResponse{}, err
	}
	var out protocol.EnrollResponse
	_, err = a.do(ctx, "POST", "/api/v1/enroll", strings.NewReader(string(body)), "application/json", &out)
	return out, err
}

// ServerTime returns the server's clock, from the Date header of the health response.
func (a *API) ServerTime(ctx context.Context) (time.Time, error) {
	resp, err := a.do(ctx, "GET", "/api/v1/health", nil, "", nil)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()
	return http.ParseTime(resp.Header.Get("Date"))
}

// WhoAmI returns the device the token belongs to.
func (a *API) WhoAmI(ctx context.Context) (protocol.Device, error) {
	var d protocol.Device
	_, err := a.do(ctx, "GET", "/api/v1/whoami", nil, "", &d)
	return d, err
}

// Push uploads the handoff: the bundle file is streamed, never read into memory.
func (a *API) Push(ctx context.Context, meta protocol.HandoffMeta, bundlePath string) (protocol.CreateResponse, error) {
	var out protocol.CreateResponse
	f, err := os.Open(bundlePath)
	if err != nil {
		return out, err
	}
	defer f.Close()
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := func() error {
			w, err := mw.CreateFormField("meta")
			if err != nil {
				return err
			}
			if err := json.NewEncoder(w).Encode(meta); err != nil {
				return err
			}
			w, err = mw.CreateFormFile("bundle", meta.SessionID+".tar.gz")
			if err != nil {
				return err
			}
			if _, err := io.Copy(w, f); err != nil {
				return err
			}
			return mw.Close()
		}()
		pw.CloseWithError(err)
	}()
	_, err = a.do(ctx, "POST", "/api/v1/handoffs", pr, mw.FormDataContentType(), &out)
	pr.CloseWithError(errors.New("done"))
	return out, err
}

// ListParams are the list filters.
type ListParams struct {
	Project, Device, Status, Warning, Query, Cursor string
	Limit                                           int
}

// List returns the handoffs.
func (a *API) List(ctx context.Context, p ListParams) (protocol.HandoffList, error) {
	q := url.Values{}
	for k, v := range map[string]string{"project": p.Project, "device": p.Device, "status": p.Status,
		"warning": p.Warning, "q": p.Query, "cursor": p.Cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if p.Limit > 0 {
		q.Set("limit", fmt.Sprint(p.Limit))
	}
	var l protocol.HandoffList
	_, err := a.do(ctx, "GET", "/api/v1/handoffs?"+q.Encode(), nil, "", &l)
	return l, err
}

// Get returns a handoff's details.
func (a *API) Get(ctx context.Context, id string) (protocol.Handoff, error) {
	var h protocol.Handoff
	_, err := a.do(ctx, "GET", "/api/v1/handoffs/"+url.PathEscape(id), nil, "", &h)
	return h, err
}

// Download writes the bundle to w and returns the sha256 sent by the server.
func (a *API) Download(ctx context.Context, id string, w io.Writer) (string, error) {
	resp, err := a.do(ctx, "GET", "/api/v1/handoffs/"+url.PathEscape(id)+"/bundle", nil, "", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, resp.Body)
	return resp.Header.Get(protocol.HeaderSHA256), err
}

// Pickup records the pickup.
func (a *API) Pickup(ctx context.Context, id, targetCwd string) error {
	b, _ := json.Marshal(protocol.PickupRequest{TargetCwd: targetCwd, OS: runtime.GOOS, Arch: runtime.GOARCH})
	resp, err := a.do(ctx, "POST", "/api/v1/handoffs/"+url.PathEscape(id)+"/pickup", strings.NewReader(string(b)), "application/json", nil)
	if err == nil {
		resp.Body.Close()
	}
	return err
}
