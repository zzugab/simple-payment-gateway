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
