// Package gogtest provides a stub transport for testing GOG clients without a network.
package gogtest

import (
	"bytes"
	"io"
	"net/http"
	"sync"
)

// Transport records requests and answers each with Respond, or 200 "{}" without one. call counts
// from 1.
type Transport struct {
	Respond func(req *http.Request, call int) *http.Response

	mu       sync.Mutex
	requests []*http.Request
	bodies   [][]byte
}

// Answer is a Transport that gives every request the same JSON answer.
func Answer(status int, body string) *Transport {
	return &Transport{
		Respond: func(*http.Request, int) *http.Response { return JSON(status, body) },
	}
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	t.mu.Lock()
	t.requests = append(t.requests, req)
	t.bodies = append(t.bodies, body)
	call := len(t.requests)
	t.mu.Unlock()

	var resp *http.Response
	if t.Respond == nil {
		resp = JSON(http.StatusOK, "{}")
	} else {
		resp = t.Respond(req, call)
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	resp.Request = req
	return resp, nil
}

// Client returns an http.Client that sends through t.
func (t *Transport) Client() *http.Client { return &http.Client{Transport: t} }

// Requests returns the requests seen so far, in order.
func (t *Transport) Requests() []*http.Request {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]*http.Request(nil), t.requests...)
}

// Bodies returns the bodies of the requests seen so far, in order.
func (t *Transport) Bodies() [][]byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([][]byte(nil), t.bodies...)
}

// Calls returns how many requests t has seen.
func (t *Transport) Calls() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.requests)
}

// URLs returns the URLs of the requests seen so far, in order.
func (t *Transport) URLs() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	urls := make([]string, len(t.requests))
	for i, r := range t.requests {
		urls[i] = r.URL.String()
	}
	return urls
}

// Authorizations returns the Authorization header of each request seen so far, in order.
func (t *Transport) Authorizations() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	headers := make([]string, len(t.requests))
	for i, r := range t.requests {
		headers[i] = r.Header.Get("Authorization")
	}
	return headers
}

// JSON is a response with a JSON body.
func JSON(status int, body string) *http.Response {
	return Response(status, "application/json; charset=utf-8", []byte(body))
}

// HTML is a response with an HTML body.
func HTML(status int, body string) *http.Response {
	return Response(status, "text/html; charset=utf-8", []byte(body))
}

// Bytes is a response with a body of raw bytes.
func Bytes(status int, body []byte) *http.Response {
	return Response(status, "application/octet-stream", body)
}

// Response is a response with the given content type and body.
func Response(status int, contentType string, body []byte) *http.Response {
	h := http.Header{}
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	return &http.Response{
		StatusCode:    status,
		Status:        http.StatusText(status),
		Header:        h,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

// Text is a response with a plain-text body.
func Text(status int, body string) *http.Response {
	return Response(status, "text/plain; charset=utf-8", []byte(body))
}
