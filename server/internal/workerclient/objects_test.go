package workerclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestDeleteObjects(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	var gotKeys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		var body struct {
			Keys []string `json:"keys"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		gotKeys = body.Keys
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"deleted":2}`))
	}))
	defer srv.Close()

	client, err := New(srv.URL, "potato-token", "r1")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	n, err := client.DeleteObjects(context.Background(), []string{"media/a", "archives/b"})
	if err != nil {
		t.Fatalf("DeleteObjects: %v", err)
	}
	if n != 2 {
		t.Errorf("deleted = %d, want 2", n)
	}
	if gotMethod != http.MethodDelete || gotPath != "/objects" || gotAuth != "Bearer potato-token" {
		t.Errorf("request = %s %s %q", gotMethod, gotPath, gotAuth)
	}
	if len(gotKeys) != 2 || gotKeys[0] != "media/a" || gotKeys[1] != "archives/b" {
		t.Errorf("keys = %v", gotKeys)
	}
	if n, err := client.DeleteObjects(context.Background(), nil); err != nil || n != 0 {
		t.Errorf("empty DeleteObjects = %d, %v, want 0, nil (no request)", n, err)
	}
}

func TestDeleteObjectsChunksAtTheWorkerCap(t *testing.T) {
	var sizes []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Keys []string `json:"keys"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		sizes = append(sizes, len(body.Keys))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"deleted":` + strconv.Itoa(len(body.Keys)) + `}`))
	}))
	defer srv.Close()

	client, err := New(srv.URL, "potato-token", "r1")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	keys := make([]string, 150)
	for i := range keys {
		keys[i] = "media/x/" + strconv.Itoa(i)
	}
	n, err := client.DeleteObjects(context.Background(), keys)
	if err != nil {
		t.Fatalf("DeleteObjects: %v", err)
	}
	if n != 150 {
		t.Errorf("deleted = %d, want 150", n)
	}
	if len(sizes) != 2 || sizes[0] != 100 || sizes[1] != 50 {
		t.Errorf("request sizes = %v, want [100 50]", sizes)
	}
}
