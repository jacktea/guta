package websync

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

var (
	// ErrRemoteNotFound indicates a WebDAV resource does not exist (404/410).
	ErrRemoteNotFound = errors.New("websync: remote resource not found")
	// ErrPreconditionFailed indicates If-Match detected a remote change (412).
	ErrPreconditionFailed = errors.New("websync: remote precondition failed")
	// ErrIfMatchUnsupported indicates the server rejected If-Match (405/501).
	ErrIfMatchUnsupported = errors.New("websync: server does not support If-Match")
	// ErrRemoteDeleted signals a node disappeared during conditional push.
	ErrRemoteDeleted = errors.New("websync: remote node was physically deleted")
)

// Resource is one PROPFIND Depth:1 entry normalized relative to the base URL.
type Resource struct {
	Path         string
	IsCollection bool
	ETag         string
	LastModified time.Time
	Size         int64
}

// HeadResult is the result of a HEAD probe.
type HeadResult struct {
	Exists       bool
	ETag         string
	Size         int64
	LastModified time.Time
}

// Client is a small standard-verbs WebDAV client (PROPFIND, GET, PUT, HEAD,
// DELETE, MKCOL) over net/http.
type Client struct {
	base   *url.URL
	baseNo string // base URL path without trailing slash
	user   string
	pass   string
	hc     *http.Client

	mu                 sync.Mutex
	ifMatchUnsupported bool
	ensured            map[string]bool
}

// NewClient constructs a WebDAV client for the given base URL and credentials.
func NewClient(remoteURL, username, password string, hc *http.Client) (*Client, error) {
	trimmed, err := ValidateRemoteURL(remoteURL)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("websync: parse remote URL: %w", err)
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		base:    u,
		baseNo:  strings.TrimRight(u.Path, "/"),
		user:    username,
		pass:    password,
		hc:      hc,
		ensured: make(map[string]bool),
	}, nil
}

// IfMatchUnsupported reports whether the server has been observed to reject If-Match.
func (c *Client) IfMatchUnsupported() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ifMatchUnsupported
}

// MarkIfMatchUnsupported records that the server does not support If-Match.
func (c *Client) MarkIfMatchUnsupported() {
	c.mu.Lock()
	c.ifMatchUnsupported = true
	c.mu.Unlock()
}

// URLFor resolves a path relative to the WebDAV base URL.
func (c *Client) URLFor(rel string) string {
	rel = strings.TrimLeft(rel, "/")
	p := c.baseNo
	if rel != "" {
		p = p + "/" + rel
	}
	if p == "" {
		p = "/"
	}
	u := *c.base
	u.Path = p
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func (c *Client) newRequest(ctx context.Context, method, rel string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.URLFor(rel), body)
	if err != nil {
		return nil, err
	}
	if c.user != "" || c.pass != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	req.Header.Set("User-Agent", "Gota-WebDAV/1.0")
	return req, nil
}

func (c *Client) do(req *http.Request) (*http.Response, error) {
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("websync: %s %s: %w", req.Method, req.URL.Path, err)
	}
	return resp, nil
}

func readErrorBody(body io.Reader) string {
	if body == nil {
		return ""
	}
	raw, _ := io.ReadAll(io.LimitReader(body, 512))
	return strings.TrimSpace(string(raw))
}

func (c *Client) relFromHref(href string) (string, bool) {
	href = strings.TrimSpace(href)
	if href == "" {
		return "", false
	}
	parsed, err := url.Parse(href)
	if err != nil {
		return "", false
	}
	p := parsed.Path
	if p == "" {
		return "", false
	}
	if unescaped, err := url.PathUnescape(p); err == nil {
		p = unescaped
	}
	if c.baseNo != "" {
		if !strings.HasPrefix(p, "/") {
			p = c.baseNo + "/" + p
		}
		if p == c.baseNo || p == c.baseNo+"/" {
			return "", true
		}
		prefix := c.baseNo + "/"
		if !strings.HasPrefix(p, prefix) {
			return "", false
		}
		p = strings.TrimPrefix(p, prefix)
	} else {
		p = strings.TrimLeft(p, "/")
	}
	return p, true
}

type davMultistatus struct {
	XMLName   xml.Name      `xml:"multistatus"`
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	Propstats []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	ETag          string `xml:"getetag"`
	LastModified  string `xml:"getlastmodified"`
	ContentLength string `xml:"getcontentlength"`
	ResourceType  struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"resourcetype"`
}

const propfindBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:">
  <d:prop>
    <d:getetag/>
    <d:getlastmodified/>
    <d:getcontentlength/>
    <d:resourcetype/>
  </d:prop>
</d:propfind>`

// Propfind issues PROPFIND with the requested Depth ("0" or "1").
func (c *Client) Propfind(ctx context.Context, rel, depth string) ([]Resource, error) {
	req, err := c.newRequest(ctx, "PROPFIND", rel, strings.NewReader(propfindBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, ErrRemoteNotFound
	}
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("websync: PROPFIND %s status %d: %s", rel, resp.StatusCode, readErrorBody(resp.Body))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("websync: read PROPFIND response: %w", err)
	}
	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("websync: parse PROPFIND XML: %w", err)
	}
	out := make([]Resource, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		relPath, ok := c.relFromHref(r.Href)
		if !ok {
			continue
		}
		isCollection := strings.HasSuffix(strings.TrimSpace(r.Href), "/")
		res := Resource{Path: strings.Trim(relPath, "/")}
		for _, ps := range r.Propstats {
			if ps.Status != "" && !strings.Contains(ps.Status, " 200 ") {
				continue
			}
			if ps.Prop.ETag != "" {
				res.ETag = strings.TrimSpace(ps.Prop.ETag)
			}
			if ps.Prop.LastModified != "" {
				if t, err := http.ParseTime(ps.Prop.LastModified); err == nil {
					res.LastModified = t
				}
			}
			if ps.Prop.ContentLength != "" {
				if n, err := parseInt64(ps.Prop.ContentLength); err == nil {
					res.Size = n
				}
			}
			if ps.Prop.ResourceType.Collection != nil {
				isCollection = true
			}
		}
		if relPath == "" && rel != "" {
			// The collection itself.
			isCollection = true
		}
		res.IsCollection = isCollection
		out = append(out, res)
	}
	return out, nil
}

func parseInt64(s string) (int64, error) {
	var n int64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n, err
}

// Head probes resource existence, ETag, size and last-modified time.
func (c *Client) Head(ctx context.Context, rel string) (HeadResult, error) {
	req, err := c.newRequest(ctx, http.MethodHead, rel, nil)
	if err != nil {
		return HeadResult{}, err
	}
	resp, err := c.do(req)
	if err != nil {
		return HeadResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return HeadResult{Exists: false}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return HeadResult{}, fmt.Errorf("websync: HEAD %s status %d", rel, resp.StatusCode)
	}
	res := HeadResult{
		Exists: true,
		ETag:   strings.TrimSpace(resp.Header.Get("ETag")),
		Size:   resp.ContentLength,
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			res.LastModified = t
		}
	}
	return res, nil
}

// DownloadStream is a streaming response body for large assets.
// The caller must close Body.
type DownloadStream struct {
	Body          io.ReadCloser
	ETag          string
	LastModified  time.Time
	ContentLength int64
}

// GetStream opens a streaming GET request without buffering the response body.
func (c *Client) GetStream(ctx context.Context, rel string) (*DownloadStream, error) {
	req, err := c.newRequest(ctx, http.MethodGet, rel, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		_ = resp.Body.Close()
		return nil, ErrRemoteNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := readErrorBody(resp.Body)
		_ = resp.Body.Close()
		return nil, fmt.Errorf("websync: GET %s status %d: %s", rel, resp.StatusCode, msg)
	}
	out := &DownloadStream{
		Body:          resp.Body,
		ETag:          strings.TrimSpace(resp.Header.Get("ETag")),
		ContentLength: resp.ContentLength,
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			out.LastModified = t
		}
	}
	return out, nil
}

// Get downloads a resource and returns its bytes, ETag and last-modified time.
func (c *Client) Get(ctx context.Context, rel string) ([]byte, string, time.Time, error) {
	req, err := c.newRequest(ctx, http.MethodGet, rel, nil)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, "", time.Time{}, ErrRemoteNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", time.Time{}, fmt.Errorf("websync: GET %s status %d: %s", rel, resp.StatusCode, readErrorBody(resp.Body))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, "", time.Time{}, fmt.Errorf("websync: read GET %s: %w", rel, err)
	}
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	var mod time.Time
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			mod = t
		}
	}
	return raw, etag, mod, nil
}

// Put uploads bytes. When ifMatch is non-empty and the server supports it, the
// request carries If-Match: <ifMatch>. Returns the response ETag (may be empty).
func (c *Client) Put(ctx context.Context, rel string, data []byte, ifMatch string, contentType string) (string, error) {
	return c.PutReader(ctx, rel, bytes.NewReader(data), int64(len(data)), ifMatch, contentType)
}

// PutReader streams a request body without buffering it in memory. size may be
// -1 when the length is unknown (the request uses chunked transfer encoding).
func (c *Client) PutReader(ctx context.Context, rel string, body io.Reader, size int64, ifMatch string, contentType string) (string, error) {
	req, err := c.newRequest(ctx, http.MethodPut, rel, body)
	if err != nil {
		return "", err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	req.Header.Set("Content-Type", contentType)
	if size >= 0 {
		req.ContentLength = size
	}
	sentIfMatch := false
	if ifMatch != "" && !c.IfMatchUnsupported() {
		req.Header.Set("If-Match", ifMatch)
		sentIfMatch = true
	}
	resp, err := c.do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		return "", fmt.Errorf("%w: PUT %s", ErrPreconditionFailed, rel)
	}
	if sentIfMatch && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
		return "", fmt.Errorf("%w: PUT %s status %d", ErrIfMatchUnsupported, rel, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("websync: PUT %s status %d: %s", rel, resp.StatusCode, readErrorBody(resp.Body))
	}
	return strings.TrimSpace(resp.Header.Get("ETag")), nil
}

// Delete removes a remote resource. Missing resources are treated as success.
func (c *Client) Delete(ctx context.Context, rel string) error {
	req, err := c.newRequest(ctx, http.MethodDelete, rel, nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("websync: DELETE %s status %d: %s", rel, resp.StatusCode, readErrorBody(resp.Body))
	}
	return nil
}

// Mkcol creates a collection. Existing collections (405) are treated as success.
func (c *Client) Mkcol(ctx context.Context, rel string) error {
	req, err := c.newRequest(ctx, "MKCOL", rel, nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil
	}
	return fmt.Errorf("websync: MKCOL %s status %d: %s", rel, resp.StatusCode, readErrorBody(resp.Body))
}

// EnsureCollection creates rel (and missing ancestors) if needed, caching success.
func (c *Client) EnsureCollection(ctx context.Context, rel string) error {
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel == "" || rel == "." {
		return nil
	}
	c.mu.Lock()
	if c.ensured[rel] {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	if err := c.Mkcol(ctx, rel+"/"); err != nil {
		// Retry after ensuring parent for 409 Conflict / 404.
		if strings.Contains(err.Error(), " 409 ") || strings.Contains(err.Error(), " 404 ") {
			if parent := path.Dir(rel); parent != "." && parent != "" {
				if perr := c.EnsureCollection(ctx, parent); perr != nil {
					return perr
				}
				if err2 := c.Mkcol(ctx, rel+"/"); err2 != nil {
					return err2
				}
			} else {
				return err
			}
		} else {
			return err
		}
	}
	c.mu.Lock()
	c.ensured[rel] = true
	if parent := path.Dir(rel); parent != "." && parent != "" {
		c.ensured[parent] = true
	}
	c.mu.Unlock()
	return nil
}
