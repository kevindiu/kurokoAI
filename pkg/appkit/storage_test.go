package appkit

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBlobStorage_PutGetListDeleteAndRoute(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APP_BLOB_DIR", dir)
	t.Setenv("APP_BASE_PATH", "/apps/photos")

	app, err := New(Config{Title: "Photos"})
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte("hello receipt pdf content")
	meta, err := app.PutBlob("receipt.txt", "text/plain", payload)
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	if meta.URL != "/apps/photos/_blobs/"+meta.ID {
		t.Fatalf("unexpected BlobURL: %q", meta.URL)
	}

	gotMeta, gotData, err := app.GetBlob(meta.ID)
	if err != nil || !bytes.Equal(gotData, payload) || gotMeta.Filename != "receipt.txt" {
		t.Fatalf("GetBlob mismatch: meta=%+v err=%v", gotMeta, err)
	}

	// Verify HTTP route /_blobs/{id}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/_blobs/"+meta.ID, nil)
	app.Mux().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != string(payload) {
		t.Fatalf("expected 200 and payload on /_blobs/%s, got %d %q", meta.ID, rec.Code, rec.Body.String())
	}

	// Path traversal blocked
	if _, _, err := app.GetBlob("../../etc/passwd"); err == nil {
		t.Fatal("expected path traversal blob id to be rejected")
	}

	list, err := app.ListBlobs()
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 blob, got %d err=%v", len(list), err)
	}

	if err := app.DeleteBlob(meta.ID); err != nil {
		t.Fatalf("DeleteBlob: %v", err)
	}
	if list2, _ := app.ListBlobs(); len(list2) != 0 {
		t.Fatalf("expected 0 blobs after delete, got %d", len(list2))
	}
}
