// Package money handles amounts of money: ISO 4217 currency codes and
// amounts held as whole numbers of the currency's minor unit (cents,
// pence, yen). Amounts are never floating point, so they never round by
// accident.
package money

import (
	"errors"
	"strconv"
	"strings"
)

// MaxAmount caps any single amount at 10^12 minor units (ten billion
// dollars, euros...). Arithmetic on amounts below it cannot overflow.
const MaxAmount int64 = 1_000_000_000_000

// exponents lists the ISO 4217 currencies in use (2026) whose minor unit is
// not hundredths. Every other code in codes uses two decimals.
var exponents = map[string]int{
	"BIF": 0, "CLP": 0, "DJF": 0, "GNF": 0, "ISK": 0, "JPY": 0, "KMF": 0, "KRW": 0, "PYG": 0,
	"RWF": 0, "UGX": 0, "VND": 0, "VUV": 0, "XAF": 0, "XOF": 0, "XPF": 0,
	"BHD": 3, "IQD": 3, "JOD": 3, "KWD": 3, "LYD": 3, "OMR": 3, "TND": 3,
}

// codes lists the ISO 4217 currencies that are legal tender somewhere
// (funds codes, precious metals and test codes are left out).
const codes = "AED AFN ALL AMD AOA ARS AUD AWG AZN BAM BBD BDT BHD BIF BMD BND BOB BRL BSD BTN BWP BYN BZD " +
	"CAD CDF CHF CLP CNY COP CRC CUP CVE CZK DJF DKK DOP DZD EGP ERN ETB EUR FJD FKP GBP GEL GHS GIP GMD GNF " +
	"GTQ GYD HKD HNL HTG HUF IDR ILS INR IQD IRR ISK JMD JOD JPY KES KGS KHR KMF KPW KRW KWD KYD KZT LAK LBP " +
	"LKR LRD LSL LYD MAD MDL MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD OMR PAB " +
	"PEN PGK PHP PKR PLN PYG QAR RON RSD RUB RWF SAR SBD SCR SDG SEK SGD SHP SLE SOS SRD SSP STN SVC SYP SZL " +
	"THB TJS TMT TND TOP TRY TTD TWD TZS UAH UGX USD UYU UZS VES VND VUV WST XAF XCD XCG XOF XPF YER ZAR ZMW ZWG"

var known = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range strings.Fields(codes) {
		m[c] = true
	}
	return m
}()

// Codes lists every supported currency code, alphabetically.
func Codes() []string { return strings.Fields(codes) }

// Valid reports whether code is a supported ISO 4217 code (upper case).
func Valid(code string) bool { return known[code] }

// Exponent is the number of decimals of a currency's minor unit (2 for
// EUR, 0 for JPY, 3 for KWD). It is 2 for unknown codes; check Valid first.
func Exponent(code string) int {
	if e, ok := exponents[code]; ok {
		return e
	}
	return 2
}

// ValidAmount reports whether a price-like amount is positive and in range.
func ValidAmount(minor int64) bool { return minor > 0 && minor <= MaxAmount }

// Format writes an amount in minor units as a plain decimal ("12.30",
// "1200", "1.250"), the form payment providers expect.
func Format(minor int64, code string) string {
	neg := minor < 0
	if neg {
		minor = -minor
	}
	s := strconv.FormatInt(minor, 10)
	if e := Exponent(code); e > 0 {
		for len(s) <= e {
			s = "0" + s
		}
		s = s[:len(s)-e] + "." + s[len(s)-e:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

var errAmount = errors.New("Enter an amount such as 9.99.")

// Parse reads a plain decimal ("9.99", "10", "0.5") into minor units. It
// refuses more decimals than the currency has, signs, and exponents.
func Parse(s, code string) (int64, error) {
	s = strings.TrimSpace(s)
	whole, frac, _ := strings.Cut(s, ".")
	e := Exponent(code)
	if whole == "" && frac == "" || len(frac) > e || !digits(whole) || !digits(frac) || len(whole) > 13 {
		return 0, errAmount
	}
	frac += strings.Repeat("0", e-len(frac))
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil || n > MaxAmount {
		return 0, errAmount
	}
	return n, nil
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
