package orders

// CartQuote is a cart's price summary — the single source for the
// website's cart/checkout and GET /api/v1/cart/summary (mobile), so neither
// client re-implements delivery pricing.
type CartQuote struct {
	ItemsTotal float64
	// ItemCount is the number of pairs (sum of quantities).
	ItemCount int
	// HasUnavailable: some line can't be ordered as is (deactivated or not
	// enough stock in any one store) — checkout would reject it.
	HasUnavailable bool
	// DeliveryFee is the cheapest delivery for this cart: the flat fee when
	// no zone is active, else the lowest zone fee (free_from applied).
	DeliveryFee float64
	// DeliveryFrom: zones charge different fees for this cart, so
	// DeliveryFee is a lower bound ("от …"); the exact one is picked at
	// checkout.
	DeliveryFrom bool
	// Total is ItemsTotal + DeliveryFee.
	Total float64
	// Zones prices each active zone for this cart, in display order;
	// empty when zones are off or the cart is empty.
	Zones []ZoneQuote
}

// ZoneQuote is what this cart pays for delivery to one zone.
type ZoneQuote struct {
	ZoneID string
	Fee    float64
	Total  float64
}

// QuoteCart prices lines with the same rules orders.Service charges at
// checkout (DeliveryZone.FeeFor / flatFee). An empty cart has no delivery.
func QuoteCart(lines []CartLine, zones []DeliveryZone, flatFee float64) CartQuote {
	q := CartQuote{Zones: []ZoneQuote{}}
	for _, l := range lines {
		q.ItemsTotal += l.Price * float64(l.Qty)
		q.ItemCount += l.Qty
		if !l.Available() {
			q.HasUnavailable = true
		}
	}
	if len(lines) == 0 {
		return q
	}
	d := QuoteDelivery(q.ItemsTotal, zones, flatFee)
	q.DeliveryFee, q.DeliveryFrom, q.Zones = d.Fee, d.From, d.Zones
	q.Total = q.ItemsTotal + q.DeliveryFee
	return q
}

// DeliveryQuote is the delivery part of a CartQuote.
type DeliveryQuote struct {
	Fee   float64     // cheapest delivery (flat fee without zones)
	From  bool        // zones charge different fees
	Zones []ZoneQuote // per active zone, display order
}

// QuoteDelivery prices delivery for an items total: the flat fee when no
// zone is active, else every zone via DeliveryZone.FeeFor and the cheapest
// of them. The product page uses it with a single pair's price.
func QuoteDelivery(itemsTotal float64, zones []DeliveryZone, flatFee float64) DeliveryQuote {
	d := DeliveryQuote{Fee: flatFee, Zones: make([]ZoneQuote, 0, len(zones))}
	for i, z := range zones {
		fee := z.FeeFor(itemsTotal)
		d.Zones = append(d.Zones, ZoneQuote{ZoneID: z.ID, Fee: fee, Total: itemsTotal + fee})
		if i == 0 || fee < d.Fee {
			d.Fee = fee
		}
	}
	for _, zq := range d.Zones {
		if toTyiyn(zq.Fee) != toTyiyn(d.Fee) {
			d.From = true
		}
	}
	return d
}
