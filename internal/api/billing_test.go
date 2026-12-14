package api

import "testing"

func TestPaymentRoutesWithoutDatabase(t *testing.T) {
	h := testHandler(t)
	// Providers post notifications from their servers, with no Origin.
	if w := do(h, "POST", "/api/v1/pay/notify/not-an-id", "", "id=tr_x"); w.Code != 200 {
		t.Fatalf("notification refused: %d", w.Code)
	}
	// Everything else that changes state still needs this site's Origin.
	if w := do(h, "POST", "/api/v1/me/orders", "", `{"file_id":"x"}`); w.Code != 403 {
		t.Fatalf("cross-site order: %d", w.Code)
	}
	// The return address only ever redirects to the order's page.
	w := do(h, "GET", "/pay/return/11111111-2222-4333-8444-555555555555", "", "")
	if w.Code != 303 || w.Header().Get("Location") != "/#/purchases/11111111-2222-4333-8444-555555555555" {
		t.Fatalf("return: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := do(h, "GET", "/pay/return/https:%2F%2Fevil.example", "", ""); w.Code != 404 {
		t.Fatalf("open redirect: %d", w.Code)
	}
}

func TestCSVCell(t *testing.T) {
	for in, want := range map[string]string{"=HYPERLINK(1)": "'=HYPERLINK(1)", "+1": "'+1", "-2": "'-2", "@x": "'@x", "Song": "Song", "": ""} {
		if got := csvCell(in); got != want {
			t.Errorf("csvCell(%q) = %q", in, got)
		}
	}
}

func TestValidText(t *testing.T) {
	if !validText("Midnight Mead – live", 200) || validText("a\nb", 200) || validText("abc", 2) || validText("x\x7f", 10) {
		t.Fatal("validText")
	}
}
