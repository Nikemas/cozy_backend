package orders

import "testing"

func TestQuoteCart(t *testing.T) {
	free := 5000.0
	lines := []CartLine{
		{VariantID: "a", Qty: 2, Price: 1500, ProductActive: true, InStock: 5},
		{VariantID: "b", Qty: 1, Price: 2400, ProductActive: true, InStock: 1},
	}

	t.Run("no zones uses the flat fee", func(t *testing.T) {
		q := QuoteCart(lines, nil, 200)
		if q.ItemsTotal != 5400 || q.ItemCount != 3 {
			t.Fatalf("items = %v/%d, want 5400/3", q.ItemsTotal, q.ItemCount)
		}
		if q.DeliveryFee != 200 || q.DeliveryFrom || q.Total != 5600 || len(q.Zones) != 0 {
			t.Fatalf("quote = %+v, want flat 200, total 5600, no zones", q)
		}
	})

	t.Run("zones: cheapest fee, free_from applied, from flag", func(t *testing.T) {
		zones := []DeliveryZone{{ID: "z1", Fee: 300}, {ID: "z2", Fee: 150, FreeFrom: &free}, {ID: "z3", Fee: 500}}
		q := QuoteCart(lines, zones, 200)
		if q.DeliveryFee != 0 || !q.DeliveryFrom || q.Total != 5400 {
			t.Fatalf("quote = %+v, want fee 0 (z2 free from 5000), from=true, total 5400", q)
		}
		want := []ZoneQuote{{ZoneID: "z1", Fee: 300, Total: 5700}, {ZoneID: "z2", Fee: 0, Total: 5400}, {ZoneID: "z3", Fee: 500, Total: 5900}}
		if len(q.Zones) != len(want) {
			t.Fatalf("zones = %+v, want %+v", q.Zones, want)
		}
		for i := range want {
			if q.Zones[i] != want[i] {
				t.Errorf("zone %d = %+v, want %+v", i, q.Zones[i], want[i])
			}
		}
	})

	t.Run("equal zone fees are not 'from'", func(t *testing.T) {
		q := QuoteCart(lines, []DeliveryZone{{ID: "z1", Fee: 250}, {ID: "z2", Fee: 250}}, 200)
		if q.DeliveryFee != 250 || q.DeliveryFrom {
			t.Fatalf("quote = %+v, want 250 without from", q)
		}
	})

	t.Run("unavailable line is flagged and still counted", func(t *testing.T) {
		q := QuoteCart([]CartLine{{VariantID: "c", Qty: 3, Price: 100, ProductActive: true, InStock: 1}}, nil, 200)
		if !q.HasUnavailable || q.ItemsTotal != 300 {
			t.Fatalf("quote = %+v, want unavailable, items 300", q)
		}
	})

	t.Run("empty cart charges no delivery", func(t *testing.T) {
		q := QuoteCart(nil, []DeliveryZone{{ID: "z1", Fee: 300}}, 200)
		if q.ItemsTotal != 0 || q.DeliveryFee != 0 || q.Total != 0 || len(q.Zones) != 0 {
			t.Fatalf("quote = %+v, want all zero", q)
		}
	})
}
