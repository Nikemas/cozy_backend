package httpapi

import (
	"context"
	"net/http"

	"github.com/Nikemas/cozy_backend/internal/apperr"
	"github.com/Nikemas/cozy_backend/internal/catalog"
	"github.com/Nikemas/cozy_backend/internal/config"
)

// relatedProductSource is what relatedProductsHandler needs from the
// product repository: the product itself (for its category) and listing.
type relatedProductSource interface {
	catalog.RelatedLister
	GetByID(ctx context.Context, id string) (*catalog.Product, error)
}

// primaryImageGetter is the batch primary-photo lookup for product cards.
type primaryImageGetter interface {
	PrimaryForProducts(ctx context.Context, productIDs []string) (map[string]catalog.ProductImage, error)
}

// relatedProductsHandler serves GET /api/v1/products/{id}/related: the
// "may like" block under a product (catalog.PickRelated — the same rule
// the website's product page uses), as a bare array of list items. An
// unknown or inactive product is 404, like GET /api/v1/products/{id}.
func relatedProductsHandler(products relatedProductSource, images primaryImageGetter, cfg *config.Config) apperr.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		product, err := products.GetByID(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		related, err := catalog.PickRelated(r.Context(), products, product.ID, product.CategoryID)
		if err != nil {
			return err
		}
		out, err := productListItems(r.Context(), images, cfg, related)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, out)
	}
}

// productListItems wraps products with their primary photo URLs (one
// batch lookup), the item shape of GET /api/v1/products.
func productListItems(ctx context.Context, images primaryImageGetter, cfg *config.Config, items []catalog.Product) ([]productOut, error) {
	ids := make([]string, len(items))
	for i, p := range items {
		ids[i] = p.ID
	}
	primary := map[string]catalog.ProductImage{}
	if len(ids) > 0 {
		var err error
		if primary, err = images.PrimaryForProducts(ctx, ids); err != nil {
			return nil, err
		}
	}
	out := make([]productOut, len(items))
	for i, p := range items {
		po := productOut{Product: p}
		if img, ok := primary[p.ID]; ok {
			po.PhotoURL = photoURL(cfg, img.ObjectKey)
			po.ThumbURL = thumbURL(cfg, img.ObjectKey)
		}
		out[i] = po
	}
	return out, nil
}
