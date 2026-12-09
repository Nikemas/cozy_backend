//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"testing"

	"github.com/google/uuid"

	"github.com/Nikemas/cozy_backend/internal/config"
	"github.com/Nikemas/cozy_backend/internal/httpapi"
)

// GET /api/v1/products?category=<parent> includes the products of its
// subcategories: a top-level category («Мужское») usually holds no products
// itself, so filtering by it alone used to return an empty list.
func TestProductListCategoryIncludesSubcategories(t *testing.T) {
	t.Parallel()
	ctx := ctxT(t)
	tag := uuid.NewString()[:8]

	mustScan := func(q string, args ...any) string {
		t.Helper()
		var id string
		if err := testDB.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("%v\nquery: %s", err, q)
		}
		return id
	}
	addProduct := func(categoryID, name string) string {
		t.Helper()
		return mustScan(`INSERT INTO products (category_id, name_ru, name_ky, base_price, is_active)
			VALUES ($1, $2, $2, 2000, true) RETURNING id`, categoryID, name)
	}

	parent := mustScan(`INSERT INTO categories (name_ru, name_ky, slug) VALUES ($1, $1, $2) RETURNING id`,
		"Мужское "+tag, "it-men-"+tag)
	child := mustScan(`INSERT INTO categories (parent_id, name_ru, name_ky, slug) VALUES ($1, $2, $2, $3) RETURNING id`,
		parent, "Классика "+tag, "it-men-classic-"+tag)
	grandchild := mustScan(`INSERT INTO categories (parent_id, name_ru, name_ky, slug) VALUES ($1, $2, $2, $3) RETURNING id`,
		child, "Броги "+tag, "it-men-brogues-"+tag)
	other := mustScan(`INSERT INTO categories (name_ru, name_ky, slug) VALUES ($1, $1, $2) RETURNING id`,
		"Женское "+tag, "it-women-"+tag)

	inChild := addProduct(child, "Оксфорды "+tag)
	inGrandchild := addProduct(grandchild, "Броги замша "+tag)
	addProduct(other, "Туфли "+tag)

	mux := http.NewServeMux()
	httpapi.RegisterCatalogRoutes(mux, testDB, &config.Config{})
	listIDs := func(category string) []string {
		t.Helper()
		q := url.Values{"category": {category}, "sort": {"popular"}}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/products?"+q.Encode(), nil).WithContext(ctx))
		if rec.Code != http.StatusOK {
			t.Fatalf("category=%s: status = %d, body = %s", category, rec.Code, rec.Body.String())
		}
		var body struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		ids := make([]string, len(body.Items))
		for i, it := range body.Items {
			ids[i] = it.ID
		}
		if body.Total != len(ids) {
			t.Errorf("category=%s: total = %d, items = %d", category, body.Total, len(ids))
		}
		sort.Strings(ids)
		return ids
	}
	sorted := func(ids ...string) []string { sort.Strings(ids); return ids }

	tests := []struct {
		name     string
		category string
		want     []string
	}{
		{"parent by slug", "it-men-" + tag, sorted(inChild, inGrandchild)},
		{"parent by id", parent, sorted(inChild, inGrandchild)},
		{"middle level", child, sorted(inChild, inGrandchild)},
		{"leaf", grandchild, []string{inGrandchild}},
	}
	for _, tt := range tests {
		got := listIDs(tt.category)
		if len(got) != len(tt.want) {
			t.Errorf("%s: ids = %v, want %v", tt.name, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("%s: ids = %v, want %v", tt.name, got, tt.want)
				break
			}
		}
	}
}
