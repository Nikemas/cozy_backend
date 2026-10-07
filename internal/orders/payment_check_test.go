package orders

import (
	"regexp"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"

	"github.com/Nikemas/cozy_backend/internal/staff"
)

// unverifiedOrder is an online order the expiry job cancelled unconfirmed.
func unverifiedOrder() orderRow {
	return orderRow{id: "order-1", number: "COZY-20261007-001", customer: "cust-1", point: "point-1",
		status: StatusCancelled, method: PaymentOnlineCard, payment: string(PaymentCancelled), total: 5000, unverified: true}
}

func TestResolvePaymentCheckOwnerOnly(t *testing.T) {
	svc, mock := newMockService(t)
	for _, role := range []staff.Role{staff.RoleManager, staff.RolePointStaff} {
		_, err := svc.ResolvePaymentCheck(staffCtx(role), "order-1", false)
		wantAppErr(t, err, 403, "payment_check_forbidden")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("must be rejected before touching the DB: %v", err)
	}
}

func TestResolvePaymentCheckRejectsUnflaggedOrder(t *testing.T) {
	svc, mock := newMockService(t)
	row := unverifiedOrder()
	row.unverified = false
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("FOR UPDATE")).WillReturnRows(row.rows())
	mock.ExpectRollback()

	_, err := svc.ResolvePaymentCheck(staffCtx(staff.RoleOwner), "order-1", false)

	wantAppErr(t, err, 409, "payment_check_not_needed")
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

func TestResolvePaymentCheckClearsFlag(t *testing.T) {
	for _, arrived := range []bool{false, true} {
		svc, mock := newMockService(t)
		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta("FOR UPDATE")).WillReturnRows(unverifiedOrder().rows())
		mock.ExpectQuery(regexp.QuoteMeta("UPDATE orders SET payment_unverified = false, refund_required = refund_required OR $2")).
			WithArgs("order-1", arrived).
			WillReturnRows(sqlmock.NewRows([]string{"refund_required", "updated_at"}).AddRow(arrived, time.Now()))
		mock.ExpectCommit()

		o, err := svc.ResolvePaymentCheck(staffCtx(staff.RoleOwner), "order-1", arrived)

		if err != nil {
			t.Fatalf("arrived=%v: %v", arrived, err)
		}
		if o.PaymentUnverified || o.RefundRequired != arrived {
			t.Errorf("arrived=%v: unverified=%v refund=%v", arrived, o.PaymentUnverified, o.RefundRequired)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	}
}
