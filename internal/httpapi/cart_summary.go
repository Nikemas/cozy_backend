package httpapi

import (
	"context"
	"net/http"

	"github.com/Nikemas/cozy_backend/internal/apperr"
	"github.com/Nikemas/cozy_backend/internal/auth"
	"github.com/Nikemas/cozy_backend/internal/orders"
)

// cartLineLister is the subset of *orders.CartRepo cartSummaryHandler needs.
type cartLineLister interface {
	ListDetailed(ctx context.Context, customerID string) ([]orders.CartLine, error)
}

// zoneQuoteResponse is one priced delivery zone of GET /api/v1/cart/summary.
type zoneQuoteResponse struct {
	ID    string  `json:"id"`
	Fee   float64 `json:"fee"`
	Total float64 `json:"total"`
}

// cartSummaryResponse is GET /api/v1/cart/summary — orders.CartQuote on
// the wire. Pickup pays items_total (no delivery).
type cartSummaryResponse struct {
	ItemsTotal      float64             `json:"items_total"`
	ItemCount       int                 `json:"item_count"`
	HasUnavailable  bool                `json:"has_unavailable"`
	DeliveryFee     float64             `json:"delivery_fee"`
	DeliveryFeeFrom bool                `json:"delivery_fee_from"`
	Total           float64             `json:"total"`
	Zones           []zoneQuoteResponse `json:"zones"`
}

// currentFlatDeliveryFee is the live DELIVERY_FEE_SOM, as orders.Service
// charges it.
func currentFlatDeliveryFee() float64 { return orders.CurrentSettings().DeliveryFee }

// cartSummaryHandler serves GET /api/v1/cart/summary: the cart's totals and
// delivery price per active zone, computed with orders.QuoteCart — the
// same function the website's cart and checkout use — so the app shows
// the numbers the order will be charged instead of recomputing them.
// flatFee returns the current flat delivery fee (DELIVERY_FEE_SOM).
func cartSummaryHandler(repo cartLineLister, zones deliveryZoneLister, flatFee func() float64) apperr.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		customerID, ok := auth.CustomerIDFromContext(r.Context())
		if !ok {
			return apperr.Unauthorized("unauthenticated", "требуется вход в систему")
		}
		lines, err := repo.ListDetailed(r.Context(), customerID)
		if err != nil {
			return err
		}
		active, err := zones.ListActive(r.Context())
		if err != nil {
			return err
		}
		q := orders.QuoteCart(lines, active, flatFee())
		resp := cartSummaryResponse{
			ItemsTotal:      q.ItemsTotal,
			ItemCount:       q.ItemCount,
			HasUnavailable:  q.HasUnavailable,
			DeliveryFee:     q.DeliveryFee,
			DeliveryFeeFrom: q.DeliveryFrom,
			Total:           q.Total,
			Zones:           make([]zoneQuoteResponse, 0, len(q.Zones)),
		}
		for _, z := range q.Zones {
			resp.Zones = append(resp.Zones, zoneQuoteResponse{ID: z.ZoneID, Fee: z.Fee, Total: z.Total})
		}
		w.Header().Set("Cache-Control", "no-store")
		return writeJSON(w, http.StatusOK, resp)
	}
}
