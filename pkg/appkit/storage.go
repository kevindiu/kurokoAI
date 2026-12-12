package appkit

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

func maxBlobBytesLimit() int {
	if v := os.Getenv("APP_MAX_BLOB_MB"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 250 {
			return n << 20
		}
	}
	return 25 << 20 // 25 MiB default
}

// BlobMeta describes an object stored in a Topic App's isolated Blob Storage.
type BlobMeta struct {
	ID        string    `json:"id"`
	Filename  string    `json:"filename"`
	MimeType  string    `json:"mime_type"`
	SizeBytes int64     `json:"size_bytes"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
}

func (a *App) registerBlobRoute() {
	a.mux.HandleFunc("GET /_blobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		meta, data, err := a.GetBlob(id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if meta.MimeType != "" {
			w.Header().Set("Content-Type", meta.MimeType)
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		if meta.Filename != "" && !strings.HasPrefix(meta.MimeType, "image/") {
			w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename=%q`, filepath.Base(meta.Filename)))
		}
		_, _ = w.Write(data)
	})
}

// BlobURL returns the mounted sub-path URL for a stored blob (e.g. "/apps/tokyo-trip/_blobs/<id>").
func (a *App) BlobURL(id string) string {
	return a.URL("/_blobs/" + id)
}

// PutBlob stores binary data in this topic's isolated object storage directory (`APP_BLOB_DIR`).
func (a *App) PutBlob(filename, mimeType string, data []byte) (*BlobMeta, error) {
	if a.blobDir == "" {
		return nil, fmt.Errorf("blob storage not configured (APP_BLOB_DIR unset)")
	}
	limit := maxBlobBytesLimit()
	if len(data) > limit {
		return nil, fmt.Errorf("blob exceeds maximum size of %d bytes", limit)
	}
	if err := os.MkdirAll(a.blobDir, 0o755); err != nil {
		return nil, err
	}

	safeName := filepath.Base(strings.TrimSpace(filename))
	if safeName == "" || safeName == "." || safeName == "/" {
		safeName = "file.bin"
	}
	if mimeType == "" {
		if ext := filepath.Ext(safeName); ext != "" {
			mimeType = mime.TypeByExtension(ext)
		}
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
	}

	id := strings.ReplaceAll(uuid.New().String(), "-", "")
	meta := &BlobMeta{
		ID:        id,
		Filename:  safeName,
		MimeType:  mimeType,
		SizeBytes: int64(len(data)),
		URL:       a.BlobURL(id),
		CreatedAt: time.Now().UTC(),
	}

	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(a.blobDir, id+".blob"), data, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(a.blobDir, id+".meta.json"), metaBytes, 0o644); err != nil {
		_ = os.Remove(filepath.Join(a.blobDir, id+".blob"))
		return nil, err
	}
	return meta, nil
}

// GetBlob retrieves metadata and raw bytes for a stored blob ID.
func (a *App) GetBlob(id string) (*BlobMeta, []byte, error) {
	if a.blobDir == "" || !isValidBlobID(id) {
		return nil, nil, os.ErrNotExist
	}
	metaRaw, err := os.ReadFile(filepath.Join(a.blobDir, id+".meta.json"))
	if err != nil {
		return nil, nil, err
	}
	var meta BlobMeta
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		return nil, nil, err
	}
	meta.URL = a.BlobURL(meta.ID)
	data, err := os.ReadFile(filepath.Join(a.blobDir, id+".blob"))
	if err != nil {
		return nil, nil, err
	}
	return &meta, data, nil
}

// ListBlobs lists all stored objects in this topic's blob directory newest-first.
func (a *App) ListBlobs() ([]BlobMeta, error) {
	return ListBlobsInDir(a.blobDir, a.basePath)
}

// DeleteBlob removes an object and its metadata from this topic's blob storage.
func (a *App) DeleteBlob(id string) error {
	return DeleteBlobInDir(a.blobDir, id)
}

// ListBlobsInDir reads blob metadata from a topic's blob directory (also used by the Harness Control Plane).
func ListBlobsInDir(blobDir, basePath string) ([]BlobMeta, error) {
	if blobDir == "" {
		return []BlobMeta{}, nil
	}
	entries, err := os.ReadDir(blobDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BlobMeta{}, nil
		}
		return nil, err
	}
	var out []BlobMeta
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".meta.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(blobDir, e.Name()))
		if err != nil {
			continue
		}
		var m BlobMeta
		if json.Unmarshal(raw, &m) == nil {
			m.URL = strings.TrimRight(basePath, "/") + "/_blobs/" + m.ID
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if out == nil {
		out = []BlobMeta{}
	}
	return out, nil
}

// DeleteBlobInDir safely deletes a blob by ID from a blob directory.
func DeleteBlobInDir(blobDir, id string) error {
	if blobDir == "" || !isValidBlobID(id) {
		return os.ErrInvalid
	}
	_ = os.Remove(filepath.Join(blobDir, id+".meta.json"))
	return os.Remove(filepath.Join(blobDir, id+".blob"))
}

func isValidBlobID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
