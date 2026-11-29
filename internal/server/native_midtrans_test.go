package server

import "testing"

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
