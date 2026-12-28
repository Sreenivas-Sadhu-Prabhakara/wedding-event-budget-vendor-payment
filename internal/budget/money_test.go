package budget

import (
	"strings"
	"testing"
)

// Misleading way 6: a typed amount read as a different number.
func TestParseAmountGroupings(t *testing.T) {
	good := map[string]int64{
		"100000":             10000000,
		"1,00,000":           10000000, // Indian
		"100,000":            10000000, // international
		"10,000":             1000000,
		"12,34,567.5":        123456750,
		"1,234,567.05":       123456705,
		"₹ 2,50,000":         25000000,
		"₱80,500.00":         8050000,
		"Rs. 999":            99900,
		"PHP 1,000":          100000,
		"0.01":               1,
		"99,99,99,99,999.99": MaxMinor,
		"99,99,99,99,999":    9999999999900,
	}
	for in, want := range good {
		got, err := ParseAmount(in)
		if err != nil || got != want {
			t.Errorf("ParseAmount(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	bad := []string{"1,5", "1,00,00", "80,50", "1,000,00", "10,00,000,000", ",100", "100,", "1.234", "1.5.0", "-500", "abc", "", "  ", "1e5", "5.",
		"999999999999", "12 000"}
	for _, in := range bad {
		if got, err := ParseAmount(in); err == nil {
			t.Errorf("ParseAmount(%q) = %d, want an error", in, got)
		}
	}
	_, err := ParseAmount("80,50")
	if err == nil || !strings.Contains(err.Error(), `"80,50"`) || !strings.Contains(err.Error(), "full stop") {
		t.Errorf("a decimal comma should be refused naming what was typed and what to use, got %v", err)
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		c    Currency
		v    int64
		want string
	}{
		{INR, 10000000, "₹1,00,000.00"},
		{INR, 123456705, "₹12,34,567.05"},
		{INR, 99, "₹0.99"},
		{INR, -150000, "-₹1,500.00"},
		{PHP, 10000000, "₱100,000.00"},
		{PHP, 123456705, "₱1,234,567.05"},
		{PHP, 0, "₱0.00"},
	}
	for _, c := range cases {
		if got := Format(c.c, c.v); got != c.want {
			t.Errorf("Format(%s, %d) = %q, want %q", c.c, c.v, got, c.want)
		}
	}
	// round trip through the parser
	for _, v := range []int64{1, 99, 100, 123456789, 999999999900} {
		back, err := ParseAmount(Format(INR, v))
		if err != nil || back != v {
			t.Errorf("round trip of %d gave %d, %v", v, back, err)
		}
	}
}

func TestPercentRoundsHalfAwayFromZero(t *testing.T) {
	cases := []struct {
		part, whole int64
		want        string
	}{
		{1, 8, "12.5%"},     // exact
		{1, 3, "33.3%"},     // 33.33
		{2, 3, "66.7%"},     // 66.67
		{1, 2000, "0.1%"},   // 0.05 → 0.1
		{-1, 2000, "-0.1%"}, // -0.05 → -0.1
		{-1, 3000, "0.0%"},  // -0.033 → 0.0, no minus on nought
		{-25, 100, "-25.0%"},
		{9_000_000_000_000_000 / 1000, 9_000_000_000_000_000 / 1000, "100.0%"},
	}
	for _, c := range cases {
		got, ok := Percent(c.part, c.whole)
		if !ok || got != c.want {
			t.Errorf("Percent(%d, %d) = %q, want %q", c.part, c.whole, got, c.want)
		}
	}
	if _, ok := Percent(5, 0); ok {
		t.Error("a margin on nothing billed must not be a number")
	}
}

func TestParseCurrencyAndKindRefuseLabels(t *testing.T) {
	for _, in := range []string{"", "Rupees", "— choose —", "USD"} {
		if _, err := ParseCurrency(in); err == nil {
			t.Errorf("ParseCurrency(%q) accepted", in)
		}
	}
	for _, in := range []string{"", "void", "Paid to vendor"} {
		if _, err := ParseKind(in); err == nil {
			t.Errorf("ParseKind(%q) accepted", in)
		}
	}
}

func TestParseDate(t *testing.T) {
	if _, err := ParseDate("2027-02-29"); err == nil {
		t.Error("2027-02-29 accepted")
	}
	if d, err := ParseDate("2028-02-29"); err != nil || d.String() != "2028-02-29" {
		t.Errorf("leap day refused: %v", err)
	}
	if DaysBetween(MustDate("2026-12-25"), MustDate("2027-01-04")) != 10 {
		t.Error("days across a year end")
	}
}
