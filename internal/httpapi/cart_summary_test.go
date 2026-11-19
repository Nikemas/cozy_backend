package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Nikemas/cozy_backend/internal/apperr"
	"github.com/Nikemas/cozy_backend/internal/orders"
)

type fakeCartLines struct{ lines []orders.CartLine }

func (f fakeCartLines) ListDetailed(context.Context, string) ([]orders.CartLine, error) {
	return f.lines, nil
}

func flatFee(v float64) func() float64 { return func() float64 { return v } }

func getCartSummary(t *testing.T, lines []orders.CartLine, zones []orders.DeliveryZone) map[string]any {
	t.Helper()
	h := apperr.Wrap(cartSummaryHandler(fakeCartLines{lines: lines}, fakeZoneLister{zones: zones}, flatFee(200)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newCustomerRequest(http.MethodGet, "/api/v1/cart/summary", "cust-1", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCartSummaryHandlerWithZones(t *testing.T) {
	free := 5000.0
	got := getCartSummary(t,
		[]orders.CartLine{
			{VariantID: "a", Qty: 2, Price: 1500, ProductActive: true, InStock: 5},
			{VariantID: "b", Qty: 1, Price: 2400, ProductActive: false, InStock: 3},
		},
		[]orders.DeliveryZone{{ID: "z1", Fee: 300}, {ID: "z2", Fee: 150, FreeFrom: &free}},
	)
	want := map[string]any{
		"items_total": 5400.0, "item_count": 3.0, "has_unavailable": true,
		"delivery_fee": 0.0, "delivery_fee_from": true, "total": 5400.0,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	zones, _ := got["zones"].([]any)
	if len(zones) != 2 {
		t.Fatalf("zones = %v, want 2", got["zones"])
	}
	z1 := zones[0].(map[string]any)
	if z1["id"] != "z1" || z1["fee"] != 300.0 || z1["total"] != 5700.0 {
		t.Errorf("zones[0] = %v, want z1 300/5700", z1)
	}
}

func TestCartSummaryHandlerFlatAndEmpty(t *testing.T) {
	got := getCartSummary(t, []orders.CartLine{{VariantID: "a", Qty: 1, Price: 1000, ProductActive: true, InStock: 1}}, nil)
	if got["delivery_fee"] != 200.0 || got["total"] != 1200.0 || got["delivery_fee_from"] != false {
		t.Errorf("flat = %v, want fee 200, total 1200", got)
	}
	if zones, ok := got["zones"].([]any); !ok || len(zones) != 0 {
		t.Errorf("zones = %v, want []", got["zones"])
	}
	empty := getCartSummary(t, nil, nil)
	if empty["total"] != 0.0 || empty["delivery_fee"] != 0.0 {
		t.Errorf("empty = %v, want zeros", empty)
	}
}

func TestCartSummaryHandlerRequiresCustomer(t *testing.T) {
	h := apperr.Wrap(cartSummaryHandler(fakeCartLines{}, fakeZoneLister{}, flatFee(200)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/cart/summary", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}
