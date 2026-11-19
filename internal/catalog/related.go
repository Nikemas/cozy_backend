package catalog

import (
	"context"
	"fmt"
)

// RelatedLimit is how many products the "may like" block under a product
// shows — on the website and, via GET /api/v1/products/{id}/related, in
// the mobile app.
const RelatedLimit = 6

// RelatedLister is the subset of the product repository PickRelated
// needs, so tests can inject a fake.
type RelatedLister interface {
	List(ctx context.Context, f ListFilter) ([]Product, int, error)
}

// PickRelated is the single "may like" rule for both clients: products of
// the same category first, then popular ones to fill the block, without
// the product itself or duplicates, at most RelatedLimit. Popular products are fetched only when the category
// alone can't fill the block.
func PickRelated(ctx context.Context, repo RelatedLister, productID, categoryID string) ([]Product, error) {
	pageSize := RelatedLimit + 1 // +1: the product itself may be among them
	sameCategory, _, err := repo.List(ctx, ListFilter{CategoryID: categoryID, Page: 1, PageSize: pageSize})
	if err != nil {
		return nil, fmt.Errorf("list same-category products: %w", err)
	}
	candidates := sameCategory
	if len(sameCategory) < pageSize {
		popular, _, err := repo.List(ctx, ListFilter{Sort: SortPopular, Page: 1, PageSize: pageSize})
		if err != nil {
			return nil, fmt.Errorf("list popular products: %w", err)
		}
		candidates = append(append(make([]Product, 0, len(sameCategory)+len(popular)), sameCategory...), popular...)
	}

	seen := map[string]bool{productID: true}
	picked := make([]Product, 0, RelatedLimit)
	for _, p := range candidates {
		if len(picked) == RelatedLimit {
			break
		}
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		picked = append(picked, p)
	}
	return picked, nil
}
