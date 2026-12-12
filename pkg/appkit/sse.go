package appkit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// SSEWriter streams Datastar v1 Server-Sent Events (datastar-patch-elements & datastar-patch-signals).
type SSEWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

// SSE initializes a Datastar v1 SSE response stream.
func (a *App) SSE(w http.ResponseWriter, r *http.Request) (*SSEWriter, error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("streaming unsupported")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	return &SSEWriter{w: w, flusher: flusher}, nil
}

// PatchElements sends a Datastar v1 `datastar-patch-elements` event to morph HTML into the DOM.
// mode can be "" (outer default), "outer", "inner", "prepend", "append", "before", "after", or "remove".
func (s *SSEWriter) PatchElements(selector, mode, htmlFragment string) error {
	var b strings.Builder
	b.WriteString("event: datastar-patch-elements\n")
	if selector != "" {
		b.WriteString("data: selector ")
		b.WriteString(selector)
		b.WriteByte('\n')
	}
	if mode != "" {
		b.WriteString("data: mode ")
		b.WriteString(mode)
		b.WriteByte('\n')
	}
	for _, line := range strings.Split(strings.TrimSpace(htmlFragment), "\n") {
		b.WriteString("data: elements ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	if _, err := s.w.Write([]byte(b.String())); err != nil {
		return err
	}
	s.flusher.Flush()
	return nil
}

// PatchSignals sends a Datastar v1 `datastar-patch-signals` event to update client signals.
func (s *SSEWriter) PatchSignals(signals any) error {
	raw, err := json.Marshal(signals)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(s.w, "event: datastar-patch-signals\ndata: signals %s\n\n", raw); err != nil {
		return err
	}
	s.flusher.Flush()
	return nil
}

// ReadSignals parses Datastar v1 client signals from either GET (?datastar=...) or POST/PUT/PATCH JSON body.
func ReadSignals(r *http.Request, dst any) error {
	if r.Method == http.MethodGet || r.Method == http.MethodDelete {
		raw := r.URL.Query().Get("datastar")
		if raw == "" {
			return nil
		}
		return json.Unmarshal([]byte(raw), dst)
	}
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil && err.Error() != "EOF" {
		return err
	}
	return nil
}
