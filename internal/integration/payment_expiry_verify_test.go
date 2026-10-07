//go:build integration

package integration

import (
	"testing"
	"time"

	"github.com/Nikemas/cozy_backend/internal/orders"
	"github.com/Nikemas/cozy_backend/internal/payments"
	"github.com/Nikemas/cozy_backend/internal/staff"
)

// orderFlags reads an order's payment bookkeeping straight from the table.
func orderFlags(t *testing.T, orderID string) (status, payment string, unverified, refund bool) {
	t.Helper()
	err := testDB.QueryRow(`SELECT status, payment_status, payment_unverified, refund_required FROM orders WHERE id = $1`, orderID).
		Scan(&status, &payment, &unverified, &refund)
	if err != nil {
		t.Fatal(err)
	}
	return status, payment, unverified, refund
}

// TestPaymentExpiryAsksProvider: before cancelling an abandoned online
// order the expiry job asks the provider how the payment ended — a lost
// "paid" callback is applied, a confirmed unpaid one is cancelled as
// before, and one the provider can't vouch for is cancelled with
// payment_unverified, which a late callback or the owner's check clears.
// Not parallel: ExpirePending scans every order, and this test backdates rows.
func TestPaymentExpiryAsksProvider(t *testing.T) {
	ctx := ctxT(t)
	f := newFixture(t, 10, 0)
	svc, _ := newService()
	pay, bank := payTestService(svc)
	const ttl = 30 * time.Minute

	placeAbandoned := func(p *payments.Service) (*orders.Order, string) {
		t.Helper()
		o, url, _, err := p.PlaceOnlineOrder(ctx, orders.PlaceOrderInput{
			CustomerID: f.CustomerID, Items: []orders.OrderItemInput{{VariantID: f.VariantA, Quantity: 1}}, PickupPointID: strptr(f.PointA),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := testDB.ExecContext(ctx,
			`UPDATE payments SET created_at = now() - interval '1 hour' WHERE order_id = $1`, o.ID); err != nil {
			t.Fatal(err)
		}
		return o, externalID(t, url)
	}

	// bankSettles records an outcome on the bank's side only: its callback
	// to us is lost.
	bankSettles := func(ext string, st payments.Status, amount float64) {
		t.Helper()
		h, body, err := bank.SignedCallback(ext, st, amount)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := bank.ParseCallback(h, body); err != nil {
			t.Fatal(err)
		}
	}

	// 1. The bank says the payment failed → plain cancel, no flag.
	unpaid, unpaidExt := placeAbandoned(pay)
	bankSettles(unpaidExt, payments.StatusFailed, 0)
	// 2. The bank took the money but the callback never arrived.
	lost, lostExt := placeAbandoned(pay)
	bankSettles(lostExt, payments.StatusPaid, lost.TotalAmount)
	// 2b. The customer paid the first attempt (callback lost), then
	// retried and abandoned the second one.
	retried, retriedExt := placeAbandoned(pay)
	bankSettles(retriedExt, payments.StatusPaid, retried.TotalAmount)
	if _, err := pay.RetryPayment(ctx, f.CustomerID, retried.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.ExecContext(ctx,
		`UPDATE payments SET created_at = now() - interval '1 hour' WHERE order_id = $1`, retried.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := pay.ExpirePending(ctx, ttl); err != nil || n != 1 {
		t.Fatalf("first pass = %d, %v; want only the unpaid order cancelled", n, err)
	}
	if st, ps, unv, ref := orderFlags(t, retried.ID); st != "placed" || ps != "paid" || unv || ref {
		t.Errorf("paid earlier attempt: %s/%s unverified=%v refund=%v, want placed/paid", st, ps, unv, ref)
	}

	// 3. Opened on a provider that has since forgotten it (restart) → the
	// outcome is unknown. Two such orders: one gets a late callback, the
	// other is checked by the owner.
	lateCB, lateExt := placeAbandoned(pay)
	checked, _ := placeAbandoned(pay)
	restarted := payments.NewMockProvider("https://cozy.test", "tok")
	payAfterRestart := payments.NewService(testDB, restarted, svc, "https://cozy.test")
	if n, err := payAfterRestart.ExpirePending(ctx, ttl); err != nil || n != 2 {
		t.Fatalf("second pass (restarted bank) = %d, %v; want the two unknown orders cancelled", n, err)
	}

	if st, ps, unv, ref := orderFlags(t, unpaid.ID); st != "cancelled" || ps != "cancelled" || unv || ref {
		t.Errorf("unpaid: %s/%s unverified=%v refund=%v, want cancelled/cancelled, no flags", st, ps, unv, ref)
	}
	if st, ps, unv, ref := orderFlags(t, lost.ID); st != "placed" || ps != "paid" || unv || ref {
		t.Errorf("lost callback: %s/%s unverified=%v refund=%v, want placed/paid", st, ps, unv, ref)
	}
	if st := paymentStatuses(t, lost.ID); len(st) != 1 || st[0] != "paid" {
		t.Errorf("lost callback payment = %v, want [paid]", st)
	}
	for _, o := range []*orders.Order{lateCB, checked} {
		if st, _, unv, ref := orderFlags(t, o.ID); st != "cancelled" || !unv || ref {
			t.Errorf("unknown %s: %s unverified=%v refund=%v, want cancelled + payment_unverified", o.OrderNumber, st, unv, ref)
		}
	}
	// Stock: 10 - 5 reserved + 3 returned (unpaid, lateCB, checked).
	if n := stockQty(t, f.VariantA, f.PointA); n != 8 {
		t.Errorf("stock = %d, want 8", n)
	}

	// The admin "Проверить оплату" filter condition.
	var flagged int
	if err := testDB.QueryRow(`SELECT COUNT(*) FROM orders o WHERE TRUE AND o.payment_unverified AND o.customer_id = $1`,
		f.CustomerID).Scan(&flagged); err != nil || flagged != 2 {
		t.Fatalf("flagged orders = %d, %v; want 2", flagged, err)
	}

	// A late "paid" for an unverified order: refund, flag resolved.
	res := callback(t, ctx, payAfterRestart, restarted, lateExt, payments.StatusPaid, lateCB.TotalAmount)
	if !res.RefundRequired {
		t.Errorf("late paid = %+v, want refund_required", res)
	}
	if _, _, unv, ref := orderFlags(t, lateCB.ID); unv || !ref {
		t.Errorf("after late paid: unverified=%v refund=%v, want false/true", unv, ref)
	}

	// The owner checks the other one: no money on the statement.
	owner := staff.NewContextWithStaff(ctx, &staff.Staff{ID: "owner-1", Role: staff.RoleOwner})
	if _, err := svc.ResolvePaymentCheck(owner, checked.ID, false); err != nil {
		t.Fatalf("ResolvePaymentCheck: %v", err)
	}
	if _, _, unv, ref := orderFlags(t, checked.ID); unv || ref {
		t.Errorf("after check: unverified=%v refund=%v, want false/false", unv, ref)
	}
	if _, err := svc.ResolvePaymentCheck(owner, checked.ID, true); err == nil {
		t.Error("a second check of the same order must be rejected")
	}
}
