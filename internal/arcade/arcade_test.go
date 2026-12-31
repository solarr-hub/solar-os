package arcade

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestModrinthSearchAndResolveAndBlueprints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"hits": []ModResult{{ProjectID: "AANobbMI", Slug: "sodium", Title: "Sodium", Downloads: 90000000}},
			})
		case "/project/AANobbMI/version":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id": "ver-123",
					"files": []map[string]any{
						{"url": "https://cdn.modrinth.com/sodium.jar", "filename": "sodium-fabric-1.21.4.jar", "primary": true, "hashes": map[string]string{"sha512": "abc"}},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := &ModrinthClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	hits, err := c.SearchMods(context.Background(), "sodium", "fabric", "1.21.4", 5)
	if err != nil || len(hits) != 1 || hits[0].Slug != "sodium" {
		t.Fatalf("SearchMods failed: %v (%+v)", err, hits)
	}
	file, err := c.ResolveLatestFile(context.Background(), "AANobbMI", "fabric", "1.21.4")
	if err != nil || file.Filename != "sodium-fabric-1.21.4.jar" {
		t.Fatalf("ResolveLatestFile failed: %v (%+v)", err, file)
	}

	games := BuiltinGameBlueprints()
	if len(games) < 20 {
		t.Fatalf("expected >= 20 built-in game blueprints, got %d", len(games))
	}
}
