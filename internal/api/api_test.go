package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDeviceFlowPollsUntilApproved(t *testing.T) {
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/collector/device":
			json.NewEncoder(w).Encode(DeviceCode{DeviceCode: "dev", UserCode: "ABCD-EFGH", Interval: 1, ExpiresIn: 600})
		case "/api/collector/token":
			polls++
			if polls < 3 {
				w.WriteHeader(400)
				code := "authorization_pending"
				if polls == 2 {
					code = "slow_down"
				}
				json.NewEncoder(w).Encode(map[string]string{"error": code})
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "", "test")
	d, err := c.StartDevice(context.Background())
	if err != nil || d.UserCode != "ABCD-EFGH" {
		t.Fatal(d, err)
	}
	var waits []time.Duration
	tok, err := c.WaitForToken(context.Background(), d, func(d time.Duration) { waits = append(waits, d) })
	if err != nil || tok != "tok" {
		t.Fatal(tok, err)
	}
	if len(waits) != 3 || waits[2] != 6*time.Second {
		t.Errorf("slow_down must widen the interval: %v", waits)
	}
}

func TestDeniedAndExpired(t *testing.T) {
	for code, want := range map[string]error{"access_denied": ErrDenied, "expired_token": ErrExpired} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": code})
		}))
		_, err := New(srv.URL, "", "t").WaitForToken(context.Background(), &DeviceCode{DeviceCode: "x", Interval: 1, ExpiresIn: 60}, func(time.Duration) {})
		srv.Close()
		if !errors.Is(err, want) {
			t.Errorf("%s: got %v", code, err)
		}
	}
}

func TestUploadIsGzippedAndAuthenticated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("Content-Encoding") != "gzip" {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{"message": "Unauthenticated."})
			return
		}
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(zr)
		if string(body) != `{"schema":1}` {
			t.Errorf("body %s", body)
		}
		json.NewEncoder(w).Encode(UploadResult{Received: 1, Added: 1})
	}))
	defer srv.Close()
	r, err := New(srv.URL, "secret", "t").Upload(context.Background(), []byte(`{"schema":1}`))
	if err != nil || r.Added != 1 {
		t.Fatal(r, err)
	}
	_, err = New(srv.URL, "wrong", "t").Upload(context.Background(), []byte(`{}`))
	var e *Error
	if !errors.As(err, &e) || e.Status != 401 {
		t.Fatalf("want a 401 error, got %v", err)
	}
}
