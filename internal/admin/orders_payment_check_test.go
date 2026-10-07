package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"

	"github.com/Nikemas/cozy_backend/internal/config"
	"github.com/Nikemas/cozy_backend/internal/orders"
	"github.com/Nikemas/cozy_backend/internal/staff"
	"github.com/Nikemas/cozy_backend/internal/storefront"
)

// fakePaymentCheckSvc is fakeOrdersSvc plus ResolvePaymentCheck.
type fakePaymentCheckSvc struct {
	fakeOrdersSvc
	calls   int
	arrived bool
	err     error
}

func (f *fakePaymentCheckSvc) ResolvePaymentCheck(_ context.Context, _ string, moneyArrived bool) (*orders.Order, error) {
	f.calls++
	f.arrived = moneyArrived
	return f.order, f.err
}

func postPaymentCheck(h *handlers, st *staff.Staff, outcome string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := requestAs(http.MethodPost, "/admin/orders/o1/payment-check", st, url.Values{"outcome": {outcome}})
	r.SetPathValue("id", "o1")
	h.orderPaymentCheck(w, r)
	return w
}

func TestOrderPaymentCheckRecordsOutcome(t *testing.T) {
	cases := []struct {
		outcome     string
		wantArrived bool
		wantToast   string
	}{
		{paymentCheckArrived, true, "payment_check_refund"},
		{paymentCheckNotArrived, false, "payment_check_done"},
	}
	for _, c := range cases {
		svc := &fakePaymentCheckSvc{}
		h := &handlers{render: newTestRenderer(t), ordersSvc: svc}

		w := postPaymentCheck(h, ownerStaff(), c.outcome)

		if svc.calls != 1 || svc.arrived != c.wantArrived {
			t.Errorf("%s: calls=%d arrived=%v", c.outcome, svc.calls, svc.arrived)
		}
		if loc := w.Header().Get("Location"); !strings.Contains(loc, "/admin/orders/o1") || !strings.Contains(loc, c.wantToast) {
			t.Errorf("%s: redirect = %q, want toast %s", c.outcome, loc, c.wantToast)
		}
	}
}

func TestOrderPaymentCheckRejectsNonOwnerAndBadOutcome(t *testing.T) {
	svc := &fakePaymentCheckSvc{}
	h := &handlers{render: newTestRenderer(t), ordersSvc: svc}

	manager := &staff.Staff{ID: "m1", Role: staff.RoleManager, IsActive: true}
	if w := postPaymentCheck(h, manager, paymentCheckArrived); !strings.Contains(w.Header().Get("Location"), "payment_check_forbidden") {
		t.Errorf("manager redirect = %q", w.Header().Get("Location"))
	}
	if w := postPaymentCheck(h, ownerStaff(), "maybe"); !strings.Contains(w.Header().Get("Location"), "form_error") {
		t.Errorf("bad outcome redirect = %q", w.Header().Get("Location"))
	}
	if svc.calls != 0 {
		t.Errorf("ResolvePaymentCheck called %d times, want 0", svc.calls)
	}
}

func TestOrderPaymentCheckServiceError(t *testing.T) {
	svc := &fakePaymentCheckSvc{err: orders.ErrPaymentCheckNotNeeded}
	h := &handlers{render: newTestRenderer(t), ordersSvc: svc}

	w := postPaymentCheck(h, ownerStaff(), paymentCheckNotArrived)

	if loc := w.Header().Get("Location"); !strings.Contains(loc, "payment_check_not_needed") {
		t.Errorf("redirect = %q, want the apperr code in the toast", loc)
	}
}

func TestOrderDetailShowsPaymentCheckToOwnerOnly(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	h := &handlers{
		customers: storefront.NewCustomerRepo(db), // unexpected query -> error -> empty phone
		addresses: storefront.NewAddressRepo(db),
		cfg:       &config.Config{},
	}
	o := &orders.Order{ID: "o1", OrderNumber: "COZY-1", Status: orders.StatusCancelled,
		PaymentMethod: orders.PaymentOnlineCard, PaymentUnverified: true}

	rr := newTestRenderer(t)
	render := func(role staff.Role) string {
		view := h.buildOrderDetailView(context.Background(), o, role)
		if !view.PaymentUnverified || view.CanCheckPayment != (role == staff.RoleOwner) {
			t.Errorf("%s: unverified=%v canCheck=%v", role, view.PaymentUnverified, view.CanCheckPayment)
		}
		pd := PageData{Screen: "order_detail", PageTitle: "Заказ", ShowSidebar: true,
			Staff: &staff.Staff{ID: "s", Role: role, IsActive: true}, NavItems: navItemsForRole(role, "orders"), Data: view}
		w := httptest.NewRecorder()
		if err := rr.Render(w, "order_detail", pd); err != nil {
			t.Fatal(err)
		}
		return w.Body.String()
	}

	if body := render(staff.RoleOwner); !strings.Contains(body, `action="/admin/orders/o1/payment-check"`) ||
		!strings.Contains(body, "Проверьте оплату по выписке") {
		t.Error("owner must get the warning and the payment check buttons")
	}
	body := render(staff.RoleManager)
	if strings.Contains(body, "/payment-check") {
		t.Error("manager must not get the payment check buttons")
	}
	if !strings.Contains(body, "Проверьте оплату по выписке") {
		t.Error("manager must still see the payment check warning")
	}
}

func TestOrdersListPaymentCheckFilter(t *testing.T) {
	meta := &fakeOrderListMeta{}
	h := &handlers{render: newTestRenderer(t), orderMeta: meta}

	w := httptest.NewRecorder()
	h.ordersListPage(w, requestAs(http.MethodGet, "/admin/orders?check=payment", pointStaff(strPtr("mine")), nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if meta.searchFilter == nil || !meta.searchFilter.PaymentCheck {
		t.Fatalf("filter = %+v, want PaymentCheck", meta.searchFilter)
	}
	// The active chip links back to the unfiltered list.
	if !strings.Contains(w.Body.String(), `href="/admin/orders" class="admin-chip-btn active"`) {
		t.Error("active payment-check chip must toggle the filter off")
	}
}

func TestOrdersListParamsCheckRoundTrip(t *testing.T) {
	p := parseOrdersListParams(url.Values{"check": {"payment"}, "status": {"cancelled"}})
	if p.Check != paymentCheckFilter {
		t.Fatalf("Check = %q", p.Check)
	}
	if got := p.URL(); !strings.Contains(got, "check=payment") || !strings.Contains(got, "status=cancelled") {
		t.Errorf("URL = %q", got)
	}
	if p := parseOrdersListParams(url.Values{"check": {"evil"}}); p.Check != "" {
		t.Errorf("unknown check value kept: %q", p.Check)
	}
}
