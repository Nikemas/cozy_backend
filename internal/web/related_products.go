package web

import (
	"context"
	"log/slog"

	"github.com/Nikemas/cozy_backend/internal/catalog"
)

// relatedProductsLimit is catalog.RelatedLimit (the "may like" block size).
const relatedProductsLimit = catalog.RelatedLimit

// pickRelatedProducts is catalog.PickRelated — the same rule
// GET /api/v1/products/{id}/related serves to the mobile app.
func pickRelatedProducts(ctx context.Context, repo catalog.RelatedLister, productID, categoryID string) ([]catalog.Product, error) {
	return catalog.PickRelated(ctx, repo, productID, categoryID)
}

// relatedCards builds the "may like" cards for a product page. A failure
// only hides the block (logged), never the product page — as in the app.
func (h *handlers) relatedCards(ctx context.Context, productID, categoryID, lang string) []ProductCard {
	products, err := pickRelatedProducts(ctx, h.products, productID, categoryID)
	if err == nil && len(products) > 0 {
		var cards []ProductCard
		if cards, err = h.productCards(ctx, products, lang); err == nil {
			return cards
		}
	}
	if err != nil {
		slog.Warn("web: related products failed, hiding the block", "product_id", productID, "err", err)
	}
	return nil
}
