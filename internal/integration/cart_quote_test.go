//go:build integration

package integration

import (
	"testing"

	"github.com/Nikemas/cozy_backend/internal/orders"
)

// TestCartQuoteMatchesPlacedOrder: GET /api/v1/cart/summary's numbers
// (orders.QuoteCart over the stored cart and active zones) are exactly what
// PlaceOrder then charges for each zone. Not parallel: it activates zones.
func TestCartQuoteMatchesPlacedOrder(t *testing.T) {
	ctx := ctxT(t)
	deactivateZonesOnCleanup(t)
	f := newFixture(t, 10, 10)
	svc, _ := newService()
	svc.WithSettings(orders.Settings{DeliveryFee: 200})
	zoneRepo := orders.NewDeliveryZoneRepo(testDB)
	cart := orders.NewCartRepo(testDB)

	city, err := zoneRepo.Create(ctx, orders.DeliveryZoneInput{NameRu: "Город", NameKy: "Шаар", Fee: 300, FreeFrom: floatPtr(5000), IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zoneRepo.Create(ctx, orders.DeliveryZoneInput{NameRu: "Пригород", NameKy: "Чет", Fee: 600, IsActive: true, SortOrder: 1}); err != nil {
		t.Fatal(err)
	}
	if err := cart.Add(ctx, f.CustomerID, f.VariantA, 1); err != nil {
		t.Fatal(err)
	}

	quote := func() orders.CartQuote {
		t.Helper()
		lines, err := cart.ListDetailed(ctx, f.CustomerID)
		if err != nil {
			t.Fatal(err)
		}
		active, err := zoneRepo.ListActive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return orders.QuoteCart(lines, active, 200)
	}

	q := quote()
	if q.HasUnavailable || len(q.Zones) != 2 || !q.DeliveryFrom {
		t.Fatalf("quote = %+v, want 2 zones with different fees", q)
	}
	for _, zq := range q.Zones {
		o, _, err := svc.PlaceOrder(ctx, orders.PlaceOrderInput{
			CustomerID: f.CustomerID, Items: []orders.OrderItemInput{{VariantID: f.VariantA, Quantity: 1}},
			AddressID: strptr(f.AddressID), DeliveryZoneID: strptr(zq.ZoneID),
		})
		if err != nil {
			t.Fatalf("PlaceOrder zone %s: %v", zq.ZoneID, err)
		}
		if o.DeliveryFee != zq.Fee || o.TotalAmount != zq.Total {
			t.Errorf("zone %s: charged %v/%v, quoted %v/%v", zq.ZoneID, o.DeliveryFee, o.TotalAmount, zq.Fee, zq.Total)
		}
	}
	if q.Zones[0].ZoneID != city.ID || q.DeliveryFee != q.Zones[0].Fee {
		t.Errorf("cheapest = %v, want the city zone's %v", q.DeliveryFee, q.Zones[0].Fee)
	}

	// More pairs than any store holds → flagged, as checkout would reject it.
	if err := cart.UpdateQty(ctx, f.CustomerID, f.VariantA, 20); err != nil {
		t.Fatal(err)
	}
	if q := quote(); !q.HasUnavailable {
		t.Errorf("quote over stock: HasUnavailable = false")
	}
}
