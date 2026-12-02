package wpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestUploadMedia(t *testing.T) {
	const secret = "ABCDEFGHJK"
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wp-json/wpbot/v1/"+secret+"/media" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Fatalf("method = %q", r.Method)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if body["filename"] != "a.png" || body["mime_type"] != "image/png" || body["data_base64"] == "" {
			t.Fatalf("body = %v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 9, "url": "https://example.com/wp-content/uploads/a.png",
			"mime_type": "image/png", "size": 4, "filename": "a.png",
		})
	})
	client := newClientForServer(t, srv, func(c *Config) { c.RouteSecret = secret })

	media, err := client.UploadMedia(context.Background(), UploadMediaParams{
		Filename: "a.png", MimeType: "image/png", DataBase64: "raw-bytes",
	}, "idem-1")
	if err != nil {
		t.Fatalf("UploadMedia() error = %v", err)
	}
	if media.ID != 9 || media.Filename != "a.png" {
		t.Fatalf("media = %+v", media)
	}
}
