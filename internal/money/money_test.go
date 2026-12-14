package money

import "testing"

func TestFormatParse(t *testing.T) {
	cases := []struct {
		minor int64
		code  string
		text  string
	}{
		{1230, "EUR", "12.30"}, {5, "USD", "0.05"}, {1200, "JPY", "1200"}, {1250, "KWD", "1.250"}, {0, "EUR", "0.00"},
	}
	for _, c := range cases {
		if got := Format(c.minor, c.code); got != c.text {
			t.Errorf("Format(%d, %s) = %q, want %q", c.minor, c.code, got, c.text)
		}
		if got, err := Parse(c.text, c.code); err != nil || got != c.minor {
			t.Errorf("Parse(%q, %s) = %d, %v", c.text, c.code, got, err)
		}
	}
	if Format(-150, "EUR") != "-1.50" {
		t.Error("negative")
	}
	for _, bad := range []string{"", ".", "1.234", "-1", "1e3", "1,00", "abc", "99999999999999"} {
		if _, err := Parse(bad, "EUR"); err == nil {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
	if _, err := Parse("1.5", "JPY"); err == nil {
		t.Error("JPY decimals accepted")
	}
	if n, _ := Parse("9.9", "EUR"); n != 990 {
		t.Errorf("9.9 = %d", n)
	}
}

func TestCodes(t *testing.T) {
	if !Valid("EUR") || !Valid("JPY") || Valid("eur") || Valid("XXX") || Valid("XAU") {
		t.Error("Valid")
	}
	if Exponent("JPY") != 0 || Exponent("BHD") != 3 || Exponent("GBP") != 2 {
		t.Error("Exponent")
	}
	for _, c := range Codes() {
		if len(c) != 3 {
			t.Errorf("bad code %q", c)
		}
	}
}
