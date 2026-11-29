package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const monthlyPrice int64 = 99000
const monthlyCycles = 12

func nativeLabEnabled() bool {
	return os.Getenv("APP_ENV") == "development" && strings.HasPrefix(os.Getenv("MIDTRANS_SERVER_KEY"), "SB-Mid-server-")
}

func validateRecurring(req *createOrderRequest) error {
	if !req.Recurring {
		return nil
	}
	if !nativeLabEnabled() {
		return errors.New("recurring lab requires development and a Sandbox key")
	}
	if req.Amount != monthlyPrice || len(req.Items) != 1 ||
		req.Items[0].ID != "KPI-MONTH" || req.Items[0].Price != monthlyPrice || req.Items[0].Quantity != 1 {
		return errors.New("recurring requires one KPI-MONTH item at 99000 IDR")
	}
	return nil
}

func recurringSnap(payload map[string]any, start time.Time) {
	payload["enabled_payments"] = []string{"credit_card"}
	payload["credit_card"] = map[string]any{"secure": true, "save_card": true}
	payload["recurring"] = map[string]any{
		"required": true, "interval_unit": "month",
		"start_time": subscriptionTime(start),
	}
}

func subscriptionTime(t time.Time) string {
	return t.In(time.FixedZone("WIB", 7*3600)).Format("2006-01-02 15:04:05 -0700")
}

type nativePromo struct {
	OriginalAmount string `json:"original_amount"`
	Code           string `json:"code"`
}

// Never accept a smaller amount without authenticated provider promo evidence.
func verifiedPromoAmount(n midtransNotice, original, current int64, state string) (int64, string, bool) {
	amount, err := rupiah(n.GrossAmount)
	if err != nil || amount <= 0 || amount > original {
		return 0, "", false
	}
	if state != "pending" && state != "authorize" && amount != current {
		return 0, "", false
	}
	if amount == original {
		return amount, "", true
	}
	if n.Promo == nil || strings.TrimSpace(n.Promo.Code) == "" {
		return 0, "", false
	}
	before, err := rupiah(n.Promo.OriginalAmount)
	if err != nil || before != original {
		return 0, "", false
	}
	return amount, n.Promo.Code, true
}

type nativeSubscription struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func (s snapClient) createNativeSubscription(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	if !nativeLabEnabled() {
		writeAPIError(w, 403, "lab_only", "Recurring is available in the local Sandbox lab only")
		return
	}
	ctx := r.Context()
	number := chi.URLParam(r, "orderNumber")
	var oid, state string
	var start time.Time
	err := pool.QueryRow(ctx, "SELECT id,status,recurring_start_at FROM orders WHERE order_number=$1 AND recurring_requested", number).Scan(&oid, &state, &start)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAPIError(w, 404, "subscription_not_requested", "Order has no recurring consent")
		return
	}
	if err != nil || state != "paid" || !start.After(time.Now()) {
		writeAPIError(w, 409, "subscription_not_ready", "Verify the initial payment first and use a future billing date")
		return
	}
	var n midtransNotice
	if err := s.request(ctx, "GET", "https://api.sandbox.midtrans.com/v2/"+url.PathEscape(number)+"/status", nil, &n); err != nil ||
		n.OrderID != number || n.TransactionID == "" || n.PaymentType != "credit_card" || n.SavedToken == "" ||
		(n.Status != "settlement" && !(n.Status == "capture" && n.Fraud == "accept")) {
		writeAPIError(w, 409, "token_unavailable", "Verified successful card payment and One Click saved token are required")
		return
	}
	if n.TokenExpiry != "" {
		expiry, parseErr := time.ParseInLocation("2006-01-02 15:04:05", n.TokenExpiry, time.FixedZone("WIB", 7*3600))
		if parseErr != nil || !expiry.After(start) {
			writeAPIError(w, 409, "token_expired", "Saved token does not cover the billing start")
			return
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		writeAPIError(w, 500, "database_error", "Unable to reserve subscription")
		return
	}
	defer tx.Rollback(ctx)
	var currentState, transactionID string
	var original, paid int64
	err = tx.QueryRow(ctx, "SELECT o.status,o.amount,p.amount,COALESCE(p.provider_transaction_id,'') FROM orders o JOIN payments p ON p.order_id=o.id WHERE o.id=$1 AND p.provider_order_id=$2 FOR UPDATE OF p,o", oid, number).Scan(&currentState, &original, &paid, &transactionID)
	amount, _, ok := verifiedPromoAmount(n, original, paid, "settlement")
	if err != nil || currentState != "paid" || original != monthlyPrice || !ok || amount != paid || transactionID != n.TransactionID {
		writeAPIError(w, 409, "payment_unverified", "Payment changed or could not be verified")
		return
	}
	tag, err := tx.Exec(ctx, "INSERT INTO midtrans_subscriptions(order_id,status) VALUES($1,'uncertain') ON CONFLICT(order_id) DO NOTHING", oid)
	if err != nil || tx.Commit(ctx) != nil {
		writeAPIError(w, 500, "database_error", "Unable to reserve subscription")
		return
	}
	if tag.RowsAffected() != 1 {
		writeAPIError(w, 409, "subscription_exists", "Subscription already reserved; check status before retrying")
		return
	}
	body := map[string]any{
		"name": "KPI-" + strings.TrimPrefix(number, "ORD-"),
		"amount": strconv.FormatInt(monthlyPrice, 10), "currency": "IDR",
		"payment_type": "credit_card", "token": n.SavedToken,
		"schedule": map[string]any{"interval": 1, "interval_unit": "month", "max_interval": monthlyCycles, "start_time": subscriptionTime(start)},
	}
	var result nativeSubscription
	err = s.request(ctx, "POST", "https://api.sandbox.midtrans.com/v1/subscriptions", body, &result)
	if err != nil || result.ID == "" || result.Status != "active" {
		writeAPIError(w, 502, "subscription_uncertain", "Subscription outcome is uncertain; reconcile in Midtrans before retrying")
		return
	}
	saveCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := pool.Exec(saveCtx, "UPDATE midtrans_subscriptions SET provider_subscription_id=$2,status='active' WHERE order_id=$1", oid, result.ID); err != nil {
		writeAPIError(w, 500, "subscription_uncertain", "Provider acknowledged subscription; reconcile local record")
		return
	}
	writeJSON(w, 201, result)
}

func (s snapClient) nativeSubscriptionStatus(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	if !nativeLabEnabled() {
		writeAPIError(w, 403, "lab_only", "Local Sandbox lab only")
		return
	}
	var result nativeSubscription
	err := pool.QueryRow(r.Context(), "SELECT COALESCE(s.provider_subscription_id,''),s.status FROM midtrans_subscriptions s JOIN orders o ON o.id=s.order_id WHERE o.order_number=$1", chi.URLParam(r, "orderNumber")).Scan(&result.ID, &result.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAPIError(w, 404, "subscription_not_found", "Subscription is not registered")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "database_error", "Unable to read subscription")
		return
	}
	if result.ID != "" {
		var remote nativeSubscription
		if err := s.request(r.Context(), "GET", "https://api.sandbox.midtrans.com/v1/subscriptions/"+url.PathEscape(result.ID), nil, &remote); err != nil || remote.ID != result.ID {
			writeAPIError(w, 502, "provider_unverified", "Unable to verify subscription")
			return
		}
		result = remote
	}
	writeJSON(w, 200, result)
}

func (s snapClient) cancelNativeSubscription(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	if !nativeLabEnabled() {
		writeAPIError(w, 403, "lab_only", "Local Sandbox lab only")
		return
	}
	ctx := r.Context()
	var id string
	err := pool.QueryRow(ctx, "SELECT COALESCE(s.provider_subscription_id,'') FROM midtrans_subscriptions s JOIN orders o ON o.id=s.order_id WHERE o.order_number=$1", chi.URLParam(r, "orderNumber")).Scan(&id)
	if err != nil || id == "" {
		writeAPIError(w, 409, "subscription_unresolved", "No confirmed provider subscription ID")
		return
	}
	endpoint := "https://api.sandbox.midtrans.com/v1/subscriptions/" + url.PathEscape(id)
	var ack map[string]any
	var remote nativeSubscription
	if err := s.request(ctx, "POST", endpoint+"/disable", nil, &ack); err != nil {
		writeAPIError(w, 502, "cancel_uncertain", "Check subscription status in Midtrans")
		return
	}
	if err := s.request(ctx, "GET", endpoint, nil, &remote); err != nil || remote.ID != id || remote.Status != "inactive" {
		writeAPIError(w, 502, "cancel_uncertain", "Check subscription status in Midtrans")
		return
	}
	if _, err := pool.Exec(ctx, "UPDATE midtrans_subscriptions SET status='inactive' WHERE provider_subscription_id=$1", id); err != nil {
		writeAPIError(w, 500, "database_error", "Provider cancelled; local record not updated")
		return
	}
	writeJSON(w, 200, remote)
}
