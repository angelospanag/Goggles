// Package cloudstoragetest fakes cloudstorage.gog.com for tests: an in-memory Swift container that
// stores, lists and serves objects as the real one was captured doing, and records the calls.
package cloudstoragetest

import (
	"bytes"
	"compress/gzip"
	"crypto/md5" // Swift's Etag
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

// Object is a stored file.
type Object struct {
	Stored            []byte
	Hash              string
	LocalLastModified string
}

// Call is a request the fake answered: its method and the file it named, "" for the container.
type Call struct {
	Method string
	Name   string
}

// Storage is the fake. Its zero value is empty and ready.
type Storage struct {
	mu      sync.Mutex
	objects map[string]Object
	calls   []Call
}

// Transport returns a transport that answers requests from the fake.
func (s *Storage) Transport() *gogtest.Transport {
	return &gogtest.Transport{
		Respond: func(req *http.Request, _ int) *http.Response { return s.handle(req) },
	}
}

// Objects returns a copy of what is stored, by name.
func (s *Storage) Objects() map[string]Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.objects)
}

// Calls returns the requests answered so far.
func (s *Storage) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

// Seed puts a file in the cloud as another machine would have uploaded it, and returns its hash.
func (s *Storage) Seed(name string, content []byte, modified time.Time) string {
	stored := Gzip(content)
	hash := md5hex(stored)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.objects == nil {
		s.objects = map[string]Object{}
	}
	s.objects[name] = Object{
		Stored:            stored,
		Hash:              hash,
		LocalLastModified: modified.UTC().Format("2006-01-02T15:04:05.000000+00:00"),
	}
	return hash
}

// Gzip compresses data.
func Gzip(data []byte) []byte {
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Bytes()
}

// Inflate decompresses gzipped data.
func Inflate(data []byte) []byte {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	out, _ := io.ReadAll(r)
	return out
}

func md5hex(data []byte) string {
	sum := md5.Sum(data) // Swift's Etag
	return hex.EncodeToString(sum[:])
}

// listed is an object as Swift lists it.
type listed struct {
	Name         string `json:"name"`
	Hash         string `json:"hash"`
	Bytes        int    `json:"bytes"`
	LastModified string `json:"last_modified"`
	ContentType  string `json:"content_type"`
}

// handle answers a request whose path is /v1/{user}/{client}[/{name}].
func (s *Storage) handle(req *http.Request) *http.Response {
	segments := strings.SplitN(req.URL.EscapedPath(), "/", 5)
	name := ""
	if len(segments) == 5 {
		name, _ = url.PathUnescape(segments[4])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, Call{Method: req.Method, Name: name})
	if s.objects == nil {
		s.objects = map[string]Object{}
	}

	switch {
	case name == "" && req.Method == http.MethodGet:
		listing := make([]listed, 0, len(s.objects))
		for n, o := range s.objects {
			listing = append(listing, listed{
				Name:         n,
				Hash:         o.Hash,
				Bytes:        len(o.Stored),
				LastModified: "2026-12-05T10:34:47.305640+00:00",
				ContentType:  "application/octet-stream",
			})
		}
		data, _ := json.Marshal(listing)
		return gogtest.JSON(http.StatusOK, string(data))

	case name != "" && req.Method == http.MethodPut:
		body, _ := io.ReadAll(req.Body)
		hash := md5hex(body)
		if req.Header.Get("Etag") != hash || req.Header.Get("Content-Encoding") != "gzip" {
			return gogtest.Text(http.StatusUnprocessableEntity, "Unprocessable Entity")
		}
		s.objects[name] = Object{
			Stored:            body,
			Hash:              hash,
			LocalLastModified: req.Header.Get("X-Object-Meta-LocalLastModified"),
		}
		resp := gogtest.Response(http.StatusCreated, "", nil)
		// Unquoted, as GOG sends it.
		resp.Header.Set("ETag", hash)
		return resp

	case name != "" && req.Method == http.MethodGet:
		o, ok := s.objects[name]
		if !ok {
			break
		}
		resp := gogtest.Bytes(http.StatusOK, o.Stored)
		resp.Header.Set("Content-Encoding", "gzip")
		resp.Header.Set("ETag", o.Hash)
		resp.Header.Set("X-Object-Meta-Locallastmodified", o.LocalLastModified)
		return resp
	}
	return gogtest.Text(http.StatusNotFound, "Not Found")
}
