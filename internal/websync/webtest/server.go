// Package webtest provides an in-process standard-verbs WebDAV test server for
// sync protocol seam tests (standard and no-If-Match ETag variants).
package webtest

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type fileEntry struct {
	data    []byte
	etag    string
	modTime time.Time
}

// Server is an httptest-backed WebDAV server rooted at BasePath (default /dav).
type Server struct {
	HTTP *httptest.Server

	mu      sync.Mutex
	base    string
	files   map[string]fileEntry
	dirs    map[string]bool
	etagSeq int
	modSeq  int

	// Behavior knobs.
	RequireUser         string
	RequirePass         string
	RejectIfMatchStatus int
	AssetPUTDelay       time.Duration
	AssetGETDelay       time.Duration
	PropfindDelay       time.Duration
	IgnoreIfMatch       bool
	FailNextPutStatus   int

	// Request counters.
	propfindCalls     int64
	headCalls         int64
	getCalls          int64
	putCalls          int64
	mkcolCalls        int64
	deleteCalls       int64
	putActive         int64
	putMaxActive      int64
	assetPutActive    int64
	assetPutMaxActive int64
	assetPutCount     int64
	methods           []string
}

// New starts a new WebDAV test server.
func New() *Server {
	s := &Server{
		base:  "/dav",
		files: make(map[string]fileEntry),
		dirs:  map[string]bool{"": true},
	}
	s.HTTP = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

// URL returns the base WebDAV URL clients should configure.
func (s *Server) URL() string { return s.HTTP.URL + s.base }

// Close shuts down the test server.
func (s *Server) Close() { s.HTTP.Close() }

func (s *Server) recordMethod(method string) {
	s.mu.Lock()
	s.methods = append(s.methods, method)
	s.mu.Unlock()
}

func (s *Server) relPath(r *http.Request) string {
	p := r.URL.Path
	if strings.HasPrefix(p, s.base) {
		p = strings.TrimPrefix(p, s.base)
	}
	p = strings.TrimPrefix(p, "/")
	return strings.Trim(p, "/")
}

func (s *Server) dirExistsLocked(rel string) bool {
	if rel == "" {
		return true
	}
	return s.dirs[rel]
}

func (s *Server) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	if s.RequireUser == "" && s.RequirePass == "" {
		return true
	}
	u, p, ok := r.BasicAuth()
	if !ok || u != s.RequireUser || p != s.RequirePass {
		w.Header().Set("WWW-Authenticate", `Basic realm="test-dav"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.recordMethod(r.Method)
	if !s.checkAuth(w, r) {
		return
	}
	rel := s.relPath(r)
	switch r.Method {
	case "PROPFIND":
		s.handlePropfind(w, r, rel)
	case http.MethodHead:
		atomic.AddInt64(&s.headCalls, 1)
		s.handleHead(w, r, rel)
	case http.MethodGet:
		atomic.AddInt64(&s.getCalls, 1)
		s.handleGet(w, r, rel)
	case http.MethodPut:
		s.handlePut(w, r, rel)
	case http.MethodDelete:
		atomic.AddInt64(&s.deleteCalls, 1)
		s.handleDelete(w, r, rel)
	case "MKCOL":
		atomic.AddInt64(&s.mkcolCalls, 1)
		s.handleMkcol(w, r, rel)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

type propfindResp struct {
	XMLName   xml.Name       `xml:"D:multistatus"`
	Xmlns     string         `xml:"xmlns:D,attr"`
	Responses []propResponse `xml:"D:response"`
}

type propResponse struct {
	Href     string   `xml:"D:href"`
	Propstat propstat `xml:"D:propstat"`
}

type propstat struct {
	Prop   propValue `xml:"D:prop"`
	Status string    `xml:"D:status"`
}

type propValue struct {
	ETag          string  `xml:"D:getetag,omitempty"`
	LastModified  string  `xml:"D:getlastmodified,omitempty"`
	ContentLength string  `xml:"D:getcontentlength,omitempty"`
	ResourceType  resType `xml:"D:resourcetype"`
}

type resType struct {
	Collection *struct{} `xml:"D:collection,omitempty"`
}

func (s *Server) hrefFor(rel string, isDir bool) string {
	escaped := (&url.URL{Path: "/" + strings.TrimPrefix(path.Join(s.base, rel), "/")}).EscapedPath()
	if isDir {
		if escaped == "" || !strings.HasSuffix(escaped, "/") {
			escaped += "/"
		}
	}
	return escaped
}

func (s *Server) handlePropfind(w http.ResponseWriter, r *http.Request, rel string) {
	atomic.AddInt64(&s.propfindCalls, 1)
	if s.PropfindDelay > 0 {
		time.Sleep(s.PropfindDelay)
	}
	depth := r.Header.Get("Depth")
	if depth == "" {
		depth = "1"
	}
	s.mu.Lock()
	isFile := false
	if _, ok := s.files[rel]; ok {
		isFile = true
	}
	dirExists := s.dirExistsLocked(rel)
	if !dirExists && !isFile {
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	type item struct {
		rel   string
		isDir bool
		etag  string
		mod   time.Time
		size  int
	}
	var items []item
	if isFile {
		f := s.files[rel]
		items = append(items, item{rel: rel, isDir: false, etag: f.etag, mod: f.modTime, size: len(f.data)})
	} else {
		items = append(items, item{rel: rel, isDir: true, mod: time.Unix(1700000000, 0).UTC()})
		if depth != "0" {
			for frel, f := range s.files {
				if dirOf(frel) == rel {
					items = append(items, item{rel: frel, isDir: false, etag: f.etag, mod: f.modTime, size: len(f.data)})
				}
			}
			for drel := range s.dirs {
				if drel == "" || drel == rel {
					continue
				}
				if parentOf(drel) == rel {
					items = append(items, item{rel: drel, isDir: true, mod: time.Unix(1700000000, 0).UTC()})
				}
			}
		}
	}
	s.mu.Unlock()
	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })
	ms := propfindResp{Xmlns: "DAV:"}
	for _, it := range items {
		href := s.hrefFor(it.rel, it.isDir)
		pv := propValue{LastModified: it.mod.UTC().Format(http.TimeFormat)}
		if it.isDir {
			pv.ResourceType.Collection = &struct{}{}
		} else {
			pv.ETag = it.etag
			pv.ContentLength = fmt.Sprintf("%d", it.size)
		}
		ms.Responses = append(ms.Responses, propResponse{
			Href:     href,
			Propstat: propstat{Prop: pv, Status: "HTTP/1.1 200 OK"},
		})
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_ = xml.NewEncoder(w).Encode(ms)
}

func (s *Server) handleHead(w http.ResponseWriter, r *http.Request, rel string) {
	s.mu.Lock()
	f, ok := s.files[rel]
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("ETag", f.etag)
	w.Header().Set("Last-Modified", f.modTime.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(f.data)))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request, rel string) {
	s.mu.Lock()
	f, ok := s.files[rel]
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(rel, "objects/") && s.AssetGETDelay > 0 {
		select {
		case <-time.After(s.AssetGETDelay):
		case <-r.Context().Done():
			return
		}
	}
	w.Header().Set("ETag", f.etag)
	w.Header().Set("Last-Modified", f.modTime.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(f.data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(f.data)
}

func (s *Server) handlePut(w http.ResponseWriter, r *http.Request, rel string) {
	atomic.AddInt64(&s.putCalls, 1)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	isAsset := strings.HasPrefix(rel, "objects/")
	if isAsset && s.AssetPUTDelay > 0 {
		atomic.AddInt64(&s.assetPutActive, 1)
		cur := atomic.LoadInt64(&s.assetPutActive)
		for {
			max := atomic.LoadInt64(&s.assetPutMaxActive)
			if cur <= max || atomic.CompareAndSwapInt64(&s.assetPutMaxActive, max, cur) {
				break
			}
		}
		time.Sleep(s.AssetPUTDelay)
		atomic.AddInt64(&s.assetPutActive, -1)
		atomic.AddInt64(&s.assetPutCount, 1)
	}
	atomic.AddInt64(&s.putActive, 1)
	cur := atomic.LoadInt64(&s.putActive)
	for {
		max := atomic.LoadInt64(&s.putMaxActive)
		if cur <= max || atomic.CompareAndSwapInt64(&s.putMaxActive, max, cur) {
			break
		}
	}
	defer atomic.AddInt64(&s.putActive, -1)

	parent := dirOf(rel)
	s.mu.Lock()
	if s.FailNextPutStatus != 0 {
		code := s.FailNextPutStatus
		s.FailNextPutStatus = 0
		s.mu.Unlock()
		http.Error(w, "injected failure", code)
		return
	}
	if !s.dirExistsLocked(parent) {
		s.mu.Unlock()
		http.Error(w, "conflict: missing parent", http.StatusConflict)
		return
	}
	ifMatch := r.Header.Get("If-Match")
	if ifMatch != "" {
		if s.RejectIfMatchStatus != 0 {
			s.mu.Unlock()
			http.Error(w, "if-match rejected", s.RejectIfMatchStatus)
			return
		}
		if !s.IgnoreIfMatch {
			if existing, ok := s.files[rel]; !ok || existing.etag != ifMatch {
				s.mu.Unlock()
				http.Error(w, "precondition failed", http.StatusPreconditionFailed)
				return
			}
		}
	}
	s.etagSeq++
	s.modSeq++
	s.files[rel] = fileEntry{
		data:    append([]byte(nil), body...),
		etag:    fmt.Sprintf(`"e%d"`, s.etagSeq),
		modTime: time.Unix(1700000000+int64(s.modSeq), 0).UTC(),
	}
	etag := s.files[rel].etag
	s.mu.Unlock()
	w.Header().Set("ETag", etag)
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, rel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.files[rel]; ok {
		delete(s.files, rel)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.dirs[rel] {
		// Recursively remove files/dirs under rel.
		prefix := rel + "/"
		for f := range s.files {
			if strings.HasPrefix(f, prefix) {
				delete(s.files, f)
			}
		}
		for d := range s.dirs {
			if d == rel || strings.HasPrefix(d, prefix) {
				delete(s.dirs, d)
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleMkcol(w http.ResponseWriter, r *http.Request, rel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirs[rel] || s.files[rel].etag != "" {
		http.Error(w, "already exists", http.StatusMethodNotAllowed)
		return
	}
	parent := parentOf(rel)
	if !s.dirExistsLocked(parent) {
		http.Error(w, "missing parent", http.StatusConflict)
		return
	}
	s.dirs[rel] = true
	w.WriteHeader(http.StatusCreated)
}

func dirOf(rel string) string {
	i := strings.LastIndex(rel, "/")
	if i < 0 {
		return ""
	}
	return rel[:i]
}

func parentOf(rel string) string { return dirOf(rel) }

// --- Test helpers to inspect/mutate remote state ---

// Data returns the stored bytes for rel.
func (s *Server) Data(rel string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.files[rel]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), f.data...), true
}

// Exists reports whether rel exists as a file.
func (s *Server) Exists(rel string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.files[rel]
	return ok
}

// ETag returns the current ETag for rel.
func (s *Server) ETag(rel string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[rel].etag
}

// EnsureDir creates a directory (and parents) for test setup.
func (s *Server) EnsureDir(rel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return
	}
	parts := strings.Split(rel, "/")
	cur := ""
	for _, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur = cur + "/" + p
		}
		s.dirs[cur] = true
	}
}

// SetFile writes a test file directly on the remote, bumping its ETag.
func (s *Server) SetFile(rel string, data []byte) string {
	rel = strings.Trim(rel, "/")
	s.EnsureDir(dirOf(rel))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.etagSeq++
	s.modSeq++
	etag := fmt.Sprintf(`"e%d"`, s.etagSeq)
	s.files[rel] = fileEntry{data: append([]byte(nil), data...), etag: etag, modTime: time.Unix(1700000000+int64(s.modSeq), 0).UTC()}
	return etag
}

// TouchFile rewrites identical bytes with a new ETag/modtime (pseudo-conflict helper).
func (s *Server) TouchFile(rel string) string {
	data, ok := s.Data(rel)
	if !ok {
		return ""
	}
	return s.SetFile(rel, data)
}

// DeleteFile removes a remote file.
func (s *Server) DeleteFile(rel string) {
	s.mu.Lock()
	delete(s.files, strings.Trim(rel, "/"))
	s.mu.Unlock()
}

// HasDir reports whether a remote collection exists.
func (s *Server) HasDir(rel string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirs[strings.Trim(rel, "/")]
}

// Counters returns request counter snapshots.
func (s *Server) Counters() map[string]int64 {
	return map[string]int64{
		"propfind":      atomic.LoadInt64(&s.propfindCalls),
		"head":          atomic.LoadInt64(&s.headCalls),
		"get":           atomic.LoadInt64(&s.getCalls),
		"put":           atomic.LoadInt64(&s.putCalls),
		"mkcol":         atomic.LoadInt64(&s.mkcolCalls),
		"delete":        atomic.LoadInt64(&s.deleteCalls),
		"put_max":       atomic.LoadInt64(&s.putMaxActive),
		"asset_put_max": atomic.LoadInt64(&s.assetPutMaxActive),
		"asset_put":     atomic.LoadInt64(&s.assetPutCount),
	}
}

// Methods returns recorded request methods.
func (s *Server) Methods() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.methods...)
}
