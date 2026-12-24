package workerclient

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestPresignRequestsOneKeyAndReturnsTheSignedURL(t *testing.T) {
	worker := newFakeWorker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"url":"https://r2.example/archives/item-1/html?X-Amz-Signature=abc","expires_at":1700000300}`))
	})
	client := newTestClient(t, worker.server.URL)
	result, err := client.Presign(context.Background(), "archives/item-1/html", true)
	if err != nil {
		t.Fatalf("Presign: %v", err)
	}
	if result.URL == "" || result.ExpiresAt != 1700000300 {
		t.Errorf("result = %+v", result)
	}
	calls := worker.calls()
	if len(calls) != 1 || calls[0].Method != "GET" || calls[0].Path != "/presign" {
		t.Fatalf("calls = %+v", calls)
	}
	q := calls[0].Query
	if q != "download=1&key=archives%2Fitem-1%2Fhtml" && q != "key=archives%2Fitem-1%2Fhtml&download=1" {
		t.Errorf("query = %q, want key and download=1", q)
	}
	if calls[0].Header.Get("Authorization") != "Bearer potato-token" {
		t.Errorf("authorization = %q", calls[0].Header.Get("Authorization"))
	}
}

func TestPresignRefusesAnEmptyKeyAndAnAnswerWithoutURL(t *testing.T) {
	client := newTestClient(t, "https://worker.example")
	if _, err := client.Presign(context.Background(), "", false); err == nil {
		t.Error("empty key succeeded")
	}
	worker := newFakeWorker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"url":""}`))
	})
	client = newTestClient(t, worker.server.URL)
	if _, err := client.Presign(context.Background(), "archives/item-1/html", false); err == nil {
		t.Error("empty url answer accepted")
	}
	worker2 := newFakeWorker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"presign is not configured"}`))
	})
	client = newTestClient(t, worker2.server.URL)
	_, err := client.Presign(context.Background(), "archives/item-1/html", false)
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("err = %v, want a 503 *Error", err)
	}
}
