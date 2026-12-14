package jellyfin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Many ids are fetched in several short requests, and no ids fetch nothing.
func TestItemsBatches(t *testing.T) {
	var requests, longest int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		longest = max(longest, len(r.URL.RequestURI()))
		var items []Item
		for _, id := range strings.Split(r.URL.Query().Get("Ids"), ",") {
			items = append(items, Item{ID: id})
		}
		_ = json.NewEncoder(w).Encode(itemsResponse{Items: items})
	}))
	defer srv.Close()
	c := New(srv.URL, "key")

	if items, err := c.Items(context.Background()); err != nil || len(items) != 0 || requests != 0 {
		t.Fatalf("no ids: %d items, %d requests, err %v", len(items), requests, err)
	}

	ids := make([]string, 750) // a long-running show, all seasons selected
	for i := range ids {
		ids[i] = fmt.Sprintf("%032x", i)
	}
	items, err := c.Items(context.Background(), ids...)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != len(ids) || items[0].ID != ids[0] || items[749].ID != ids[749] {
		t.Fatalf("got %d items, want %d in order", len(items), len(ids))
	}
	if requests != 8 || longest > 8000 {
		t.Errorf("%d requests, longest URL %d bytes; want 8 requests under 8 KB", requests, longest)
	}
}
