package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVerifiedPromoAmount(t *testing.T) {
	n := midtransNotice{GrossAmount: "89100.00", Promo: &nativePromo{OriginalAmount: "99000.00", Code: "KPI10"}}
	if amount, code, ok := verifiedPromoAmount(n, 99000, 99000, "pending"); !ok || amount != 89100 || code != "KPI10" {
		t.Fatal("verified promo rejected")
	}
	n.Promo = nil
	if _, _, ok := verifiedPromoAmount(n, 99000, 99000, "pending"); ok {
		t.Fatal("unverified discount accepted")
	}
	n.Promo = &nativePromo{OriginalAmount: "100000.00", Code: "KPI10"}
	if _, _, ok := verifiedPromoAmount(n, 99000, 99000, "pending"); ok {
		t.Fatal("incorrect original amount accepted")
	}
}

func TestSuccessfulSubscriptionPayment(t *testing.T) {
	for _, tc := range []struct {
		status, fraud, method string
		want                  bool
	}{
		{"settlement", "", "credit_card", true},
		{"capture", "accept", "credit_card", true},
		{"capture", "challenge", "credit_card", false},
		{"pending", "", "credit_card", false},
		{"refund", "", "credit_card", false},
		{"settlement", "", "bank_transfer", false},
	} {
		n := midtransNotice{TransactionID: "test-id", Status: tc.status, Fraud: tc.fraud, PaymentType: tc.method}
		if got := successfulSubscriptionPayment(n); got != tc.want {
			t.Fatalf("status %s fraud %s method %s: got %v", tc.status, tc.fraud, tc.method, got)
		}
	}
}

func TestSubscriptionDetailsAllowlist(t *testing.T) {
	raw := `{"id":"sub-1","status":"active","amount":"99000","currency":"IDR","payment_type":"credit_card","token":"private-card-token","customer_details":{"email":"private@example.com"},"schedule":{"interval":1,"interval_unit":"month","current_interval":0,"max_interval":12,"previous_execution_at":null,"next_execution_at":"2026-12-29T14:00:00"},"transaction_ids":["tx-1"]}`
	var details subscriptionDetails
	if err := json.Unmarshal([]byte(raw), &details); err != nil {
		t.Fatal(err)
	}
	if details.ID != "sub-1" || details.Amount != "99000" || details.Schedule == nil || details.Schedule.CurrentInterval == nil || *details.Schedule.CurrentInterval != 0 || len(details.TransactionIDs) != 1 {
		t.Fatalf("missing subscription fields: %+v", details)
	}
	details.Verified = true
	data, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private") || strings.Contains(string(data), "token") || !strings.Contains(string(data), `"current_interval":0`) {
		t.Fatalf("unsafe or incomplete response: %s", data)
	}
}

func TestNativePromoCustomField(t *testing.T) {
	payload := snapPayload("ORD-1", 99000, "Test", "test@example.com", "", "KPI", nil)
	attachNativePromo(payload, "KPI10")
	if payload["custom_field1"] != "KPI10" {
		t.Fatal("voucher custom field missing")
	}
	if payload["transaction_details"].(map[string]any)["gross_amount"] != int64(99000) {
		t.Fatal("requested voucher must not change the order amount")
	}
	empty := map[string]any{}
	attachNativePromo(empty, "")
	if len(empty) != 0 {
		t.Fatal("empty voucher must be omitted")
	}
}

func TestNativePromoValidationAndHash(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("MIDTRANS_SERVER_KEY", "SB-Mid-server-test")
	req := validCreateOrderRequest()
	req.PromoCode = "  KPI10  "
	if err := req.validate(); err != nil {
		t.Fatal(err)
	}
	if req.PromoCode != "KPI10" {
		t.Fatal("voucher whitespace not trimmed")
	}
	first, err := req.hash()
	if err != nil {
		t.Fatal(err)
	}
	req.PromoCode = "KPI20"
	second, err := req.hash()
	if err != nil || first == second {
		t.Fatal("voucher must affect the idempotency hash")
	}
	req.PromoCode = strings.Repeat("X", 256)
	if err := req.validate(); err == nil {
		t.Fatal("oversized voucher accepted")
	}
}
