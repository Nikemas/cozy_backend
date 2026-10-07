package payments

import (
	"context"
	"errors"
	"regexp"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"

	"github.com/Nikemas/cozy_backend/internal/orders"
)

var attemptColumns = []string{"id", "provider", "provider_tx_id", "status", "amount"}

// openedAttemptsQuery matches expireOne's lookup of the attempts to verify.
var openedAttemptsQuery = regexp.QuoteMeta("provider_tx_id IS NOT NULL AND status IN ('pending', 'cancelled')")

// expectAttempt scripts that lookup returning one attempt (amount 10,
// matching orderLockRows' total).
func expectAttempt(mock sqlmock.Sqlmock, orderID, paymentID, provider, externalID string, status Status) {
	mock.ExpectQuery(openedAttemptsQuery).
		WithArgs(orderID).
		WillReturnRows(sqlmock.NewRows(attemptColumns).AddRow(paymentID, provider, externalID, string(status), 10.0))
}

// expectNoAttempt scripts the same lookup finding nothing to verify (no
// checkout session was ever opened, or the bank declined it).
func expectNoAttempt(mock sqlmock.Sqlmock, orderID string) {
	mock.ExpectQuery(openedAttemptsQuery).
		WithArgs(orderID).WillReturnRows(sqlmock.NewRows(attemptColumns))
}

// expectStillExpired scripts expireOne's lock + re-check of order-1.
func expectStillExpired(mock sqlmock.Sqlmock, payment Status) {
	mock.ExpectBegin()
	expectLockOrder(mock, orders.StatusPlaced, payment)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM orders o WHERE")).
		WithArgs(expiryTestTTL.Seconds(), "order-1").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
}

func expectExpiryScanOrder1(mock sqlmock.Sqlmock) {
	expectExpiryScan(mock).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("order-1"))
}

// openMockSession opens a mock checkout session and, unless status is
// pending, has the mock "bank" settle it — without delivering the
// callback to the service (the lost-callback case).
func openMockSession(t *testing.T, m *MockProvider, status Status) string {
	t.Helper()
	sess, err := m.CreatePayment(context.Background(), CreateRequest{PaymentID: "pay-1", Amount: 10})
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if status != StatusPending {
		h, body, err := m.SignedCallback(sess.ExternalID, status, 10)
		if err != nil {
			t.Fatalf("SignedCallback: %v", err)
		}
		if _, err := m.ParseCallback(h, body); err != nil {
			t.Fatalf("ParseCallback: %v", err)
		}
	}
	return sess.ExternalID
}

func TestExpirePendingAppliesPaidWhenCallbackWasLost(t *testing.T) {
	m := NewMockProvider("", "tok")
	creator := &fakeCreator{}
	svc, mock := newMockService(t, m, creator)
	ext := openMockSession(t, m, StatusPaid)

	expectExpiryScanOrder1(mock)
	expectAttempt(mock, "order-1", "pay-1", MockProviderName, ext, StatusPending)
	expectStillExpired(mock, StatusPending)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT status, amount FROM payments WHERE id = $1 FOR UPDATE")).
		WithArgs("pay-1").WillReturnRows(sqlmock.NewRows([]string{"status", "amount"}).AddRow("pending", 10.0))
	expectPaidUpdates(mock, "placed")
	mock.ExpectCommit()

	n, err := svc.ExpirePending(context.Background(), expiryTestTTL)

	if err != nil || n != 0 {
		t.Fatalf("ExpirePending = %d, %v; want 0 expired (order is paid), nil", n, err)
	}
	if len(creator.notified) != 1 || creator.notified[0] != "order-1" {
		t.Errorf("staff must be told about the paid order, got %v", creator.notified)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

func TestExpirePendingFollowsProviderAnswer(t *testing.T) {
	for _, tc := range []struct {
		bank     Status
		wantFlag bool
	}{
		{StatusFailed, false},
		{StatusCancelled, false},
		{StatusPending, true}, // still pending at the bank after the TTL: unconfirmed
	} {
		t.Run(string(tc.bank), func(t *testing.T) {
			m := NewMockProvider("", "tok")
			svc, mock := newMockService(t, m, &fakeCreator{})
			ext := openMockSession(t, m, tc.bank)

			expectExpiryScanOrder1(mock)
			expectAttempt(mock, "order-1", "pay-1", MockProviderName, ext, StatusPending)
			expectStillExpired(mock, StatusPending)
			expectCancelUnpaid(mock, StatusPending, orders.NotePaymentExpired)
			if tc.wantFlag {
				mock.ExpectExec(regexp.QuoteMeta("UPDATE orders SET payment_unverified = true")).
					WithArgs("order-1").WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectCommit()

			n, err := svc.ExpirePending(context.Background(), expiryTestTTL)

			if err != nil || n != 1 {
				t.Fatalf("ExpirePending = %d, %v; want 1, nil", n, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}
}

// A retry closed attempt pay-1 locally, but the customer paid it on the
// bank page and the callback was lost; the newer pay-2 was abandoned.
func TestExpirePendingAppliesPaidEarlierAttempt(t *testing.T) {
	m := NewMockProvider("", "tok")
	creator := &fakeCreator{}
	svc, mock := newMockService(t, m, creator)
	extPaid := openMockSession(t, m, StatusPaid)
	extNew := openMockSession(t, m, StatusPending)

	expectExpiryScanOrder1(mock)
	mock.ExpectQuery(openedAttemptsQuery).WithArgs("order-1").WillReturnRows(sqlmock.NewRows(attemptColumns).
		AddRow("pay-2", MockProviderName, extNew, "pending", 10.0).
		AddRow("pay-1", MockProviderName, extPaid, "cancelled", 10.0))
	expectStillExpired(mock, StatusPending)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT status, amount FROM payments WHERE id = $1 FOR UPDATE")).
		WithArgs("pay-1").WillReturnRows(sqlmock.NewRows([]string{"status", "amount"}).AddRow("cancelled", 10.0))
	expectPaidUpdates(mock, "placed") // also closes pay-2
	mock.ExpectCommit()

	n, err := svc.ExpirePending(context.Background(), expiryTestTTL)

	if err != nil || n != 0 {
		t.Fatalf("ExpirePending = %d, %v; want 0 expired (order is paid), nil", n, err)
	}
	if len(creator.notified) != 1 {
		t.Errorf("staff must be told about the paid order, got %v", creator.notified)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

func TestExpirePendingFlagsUnverifiedWhenProviderCannotConfirm(t *testing.T) {
	// Bakai's OpenBanking API has no status query: QueryStatus always fails.
	bakai := NewBakaiProvider("", "api-token", "", "", 417, "tok")
	svc, mock := newMockService(t, bakai, &fakeCreator{})

	expectExpiryScanOrder1(mock)
	expectAttempt(mock, "order-1", "pay-1", BakaiProviderName, "op-1", StatusPending)
	expectStillExpired(mock, StatusPending)
	expectCancelUnpaid(mock, StatusPending, orders.NotePaymentExpired)
	mock.ExpectExec(regexp.QuoteMeta("UPDATE orders SET payment_unverified = true")).
		WithArgs("order-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	n, err := svc.ExpirePending(context.Background(), expiryTestTTL)

	if err != nil || n != 1 {
		t.Fatalf("ExpirePending = %d, %v; want 1, nil", n, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

func TestExpirePendingSkipsOrderWhenAttemptLookupFails(t *testing.T) {
	svc, mock := newMockService(t, NewMockProvider("", "tok"), &fakeCreator{})
	expectExpiryScanOrder1(mock)
	mock.ExpectQuery(openedAttemptsQuery).WithArgs("order-1").WillReturnError(errExpiryDB)

	n, err := svc.ExpirePending(context.Background(), expiryTestTTL)

	if err != nil || n != 0 {
		t.Fatalf("ExpirePending = %d, %v; want 0, nil", n, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// stubStatusProvider is a MockProvider whose QueryStatus answers with a
// fixed status/error.
type stubStatusProvider struct {
	*MockProvider
	status Status
	err    error
}

func (p stubStatusProvider) QueryStatus(context.Context, string) (Status, error) {
	return p.status, p.err
}

func TestVerifyAttempt(t *testing.T) {
	opened := func(provider string) *paymentAttempt {
		return &paymentAttempt{id: "pay-1", provider: provider, externalID: "x", status: StatusPending}
	}
	stub := func(st Status, err error) Provider { return stubStatusProvider{NewMockProvider("", "tok"), st, err} }
	tests := []struct {
		name     string
		provider Provider
		attempt  *paymentAttempt
		want     expiryVerdict
	}{
		{"opened with another provider", NewMockProvider("", "tok"), opened(BakaiProviderName), verdictUnknown},
		{"provider doesn't know the payment", NewMockProvider("", "tok"), opened(MockProviderName), verdictUnknown},
		{"query error", stub("", errors.New("timeout")), opened(MockProviderName), verdictUnknown},
		{"provider says paid", stub(StatusPaid, nil), opened(MockProviderName), verdictPaid},
		{"provider says failed", stub(StatusFailed, nil), opened(MockProviderName), verdictUnpaid},
		{"provider says cancelled", stub(StatusCancelled, nil), opened(MockProviderName), verdictUnpaid},
		{"provider says pending", stub(StatusPending, nil), opened(MockProviderName), verdictUnknown},
		{"provider says refunded", stub(StatusRefunded, nil), opened(MockProviderName), verdictUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &Service{provider: tt.provider}
			if got := svc.verifyAttempt(context.Background(), tt.attempt); got != tt.want {
				t.Errorf("verifyAttempt = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestVerifyAttemptsAggregates(t *testing.T) {
	m := NewMockProvider("", "tok")
	failed := openMockSession(t, m, StatusFailed)
	paid := openMockSession(t, m, StatusPaid)
	svc := &Service{provider: m}
	attempt := func(id, ext string) paymentAttempt {
		return paymentAttempt{id: id, provider: MockProviderName, externalID: ext, status: StatusCancelled}
	}

	if v, a := svc.verifyAttempts(context.Background(), nil); v != verdictUnpaid || a != nil {
		t.Errorf("no attempts = %v, %v; want unpaid", v, a)
	}
	if v, _ := svc.verifyAttempts(context.Background(), []paymentAttempt{attempt("a", failed), attempt("b", "mock_lost")}); v != verdictUnknown {
		t.Errorf("one unconfirmed attempt = %v, want unknown", v)
	}
	v, a := svc.verifyAttempts(context.Background(), []paymentAttempt{attempt("a", "mock_lost"), attempt("b", paid)})
	if v != verdictPaid || a == nil || a.id != "b" {
		t.Errorf("a paid attempt = %v, %+v; want paid b", v, a)
	}
}

func TestHandleCallbackClearsPaymentUnverified(t *testing.T) {
	m := NewMockProvider("", "tok")
	svc, mock := newMockService(t, m, &fakeCreator{})
	// The money arrives after the expiry job cancelled the order unverified.
	h, body, _ := m.SignedCallback("mock_1", StatusPaid, 10)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, order_id FROM payments WHERE provider = $1 AND provider_tx_id = $2")).
		WithArgs(MockProviderName, "mock_1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "order_id"}).AddRow("pay-1", "order-1"))
	mock.ExpectQuery(regexp.QuoteMeta("FROM orders WHERE id = $1 FOR UPDATE")).
		WithArgs("order-1").WillReturnRows(orderLockRowsFlagged(orders.StatusCancelled, StatusCancelled, true))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT status, amount FROM payments WHERE id = $1 FOR UPDATE")).
		WithArgs("pay-1").WillReturnRows(sqlmock.NewRows([]string{"status", "amount"}).AddRow("cancelled", 10.0))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE payments SET raw_webhook")).
		WithArgs(sqlmock.AnyArg(), "pay-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE orders SET refund_required = true")).
		WithArgs("order-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE orders SET payment_unverified = false")).
		WithArgs("order-1", "pay-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	res, err := svc.HandleCallback(context.Background(), MockProviderName, h, body)

	if err != nil {
		t.Fatalf("HandleCallback: %v", err)
	}
	if !res.RefundRequired {
		t.Errorf("result = %+v, want refund_required", res)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}
