package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Nikemas/cozy_backend/internal/apperr"
	"github.com/Nikemas/cozy_backend/internal/catalog"
	"github.com/Nikemas/cozy_backend/internal/config"
)

type fakeRelatedSource struct {
	product  *catalog.Product
	category []catalog.Product
	popular  []catalog.Product
}

func (f fakeRelatedSource) GetByID(_ context.Context, id string) (*catalog.Product, error) {
	if f.product == nil || f.product.ID != id {
		return nil, apperr.NotFound("product_not_found", "товар не найден")
	}
	return f.product, nil
}

func (f fakeRelatedSource) List(_ context.Context, lf catalog.ListFilter) ([]catalog.Product, int, error) {
	if lf.CategoryID != "" {
		return f.category, len(f.category), nil
	}
	return f.popular, len(f.popular), nil
}

type fakePrimaryImages map[string]catalog.ProductImage

func (f fakePrimaryImages) PrimaryForProducts(context.Context, []string) (map[string]catalog.ProductImage, error) {
	return f, nil
}

func serveRelated(t *testing.T, src fakeRelatedSource, id string) *httptest.ResponseRecorder {
	t.Helper()
	h := apperr.Wrap(relatedProductsHandler(src, fakePrimaryImages{"p2": {ObjectKey: "products/p2.jpg"}}, &config.Config{}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/products/"+id+"/related", nil)
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRelatedProductsHandlerSameCategoryThenPopular(t *testing.T) {
	self := catalog.Product{ID: "p1", CategoryID: "c1"}
	src := fakeRelatedSource{
		product:  &self,
		category: []catalog.Product{self, {ID: "p2", CategoryID: "c1"}},
		popular:  []catalog.Product{{ID: "p2"}, {ID: "p3"}},
	}
	rec := serveRelated(t, src, "p1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0]["id"] != "p2" || got[1]["id"] != "p3" {
		t.Fatalf("related = %v, want p2 then p3 without p1", got)
	}
	if got[0]["photo_url"] == "" {
		t.Errorf("p2 photo_url empty, want primary photo URL")
	}
}

func TestRelatedProductsHandlerUnknownProductIs404(t *testing.T) {
	if rec := serveRelated(t, fakeRelatedSource{}, "missing"); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}
