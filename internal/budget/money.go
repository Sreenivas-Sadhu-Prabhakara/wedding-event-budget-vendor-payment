package budget

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Currency is the money an event is run in. Every amount on an event — its
// budget lines, its vendor payments, its client billing — is in that one
// currency, and totals across events are kept apart per currency: a rupee and
// a peso are never added together.
type Currency string

const (
	INR Currency = "INR" // Indian rupee, 100 paise
	PHP Currency = "PHP" // Philippine peso, 100 centavos
)

// ParseCurrency accepts only the two codes the tool knows. Anything else — a
// label submitted by a form, a typo — is refused rather than guessed.
func ParseCurrency(raw string) (Currency, error) {
	switch Currency(strings.ToUpper(strings.TrimSpace(raw))) {
	case INR:
		return INR, nil
	case PHP:
		return PHP, nil
	}
	return "", fmt.Errorf("%q is not a currency this tool keeps: use INR or PHP", raw)
}

// Symbol is the sign printed before an amount.
func (c Currency) Symbol() string {
	if c == PHP {
		return "₱"
	}
	return "₹"
}

// MaxMinor is the largest single amount accepted: 99,99,99,99,999.99 in a
// currency's minor unit (just under one thousand crore rupees, or a hundred
// billion pesos). It keeps every total the tool can build well inside the
// range a browser can hold exactly.
const MaxMinor int64 = 9_999_999_999_999

var (
	plainDigits   = regexp.MustCompile(`^[0-9]+$`)
	intlGrouping  = regexp.MustCompile(`^[0-9]{1,3}(,[0-9]{3})+$`)
	indianGroupng = regexp.MustCompile(`^[0-9]{1,2}(,[0-9]{2})*,[0-9]{3}$`)
	fraction      = regexp.MustCompile(`^[0-9]{1,2}$`)
)

// ParseAmount reads an amount as typed into minor units (paise or centavos).
//
// A comma is accepted only as a well-formed thousands separator, in Indian
// grouping (1,00,000) or international grouping (100,000). Anything else —
// "1,5", "1,00,00", "80,50" — is refused with what was typed, because
// stripping the commas would turn a decimal comma or a slip into a sum ten or a
// hundred times too large. At most two decimal places: there is no unit
// smaller than a paisa or a centavo. A leading ₹, ₱, Rs or PHP is allowed.
// Negative amounts are refused: direction comes from what is being recorded,
// never from a sign.
func ParseAmount(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	for _, prefix := range []string{"₹", "₱", "Rs.", "Rs", "rs.", "rs", "INR", "PHP", "P"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
			break
		}
	}
	if s == "" {
		return 0, fmt.Errorf("no amount was typed")
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "−") {
		return 0, fmt.Errorf("%q is negative: enter the amount without a sign", raw)
	}
	whole, frac, hasDot := strings.Cut(s, ".")
	if strings.Contains(whole, ",") {
		if !intlGrouping.MatchString(whole) && !indianGroupng.MatchString(whole) {
			return 0, fmt.Errorf("%q has a comma that is not a thousands separator: write 1,00,000 or 100,000, and use a full stop for paise or centavos", raw)
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	if !plainDigits.MatchString(whole) {
		return 0, fmt.Errorf("%q is not an amount", raw)
	}
	if hasDot && !fraction.MatchString(frac) {
		if plainDigits.MatchString(frac) {
			return 0, fmt.Errorf("%q has more than two decimal places", raw)
		}
		return 0, fmt.Errorf("%q is not an amount", raw)
	}
	if len(strings.TrimLeft(whole, "0")) > 11 {
		return 0, fmt.Errorf("%q is larger than this tool accepts", raw)
	}
	units, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not an amount", raw)
	}
	var cents int64
	if hasDot {
		if len(frac) == 1 {
			frac += "0"
		}
		cents, _ = strconv.ParseInt(frac, 10, 64)
	}
	minor := units*100 + cents
	if minor > MaxMinor {
		return 0, fmt.Errorf("%q is larger than this tool accepts", raw)
	}
	return minor, nil
}

// ParseOptionalAmount is ParseAmount where a blank field means nought.
func ParseOptionalAmount(raw string) (int64, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, nil
	}
	return ParseAmount(raw)
}

// Format prints an amount in minor units with its symbol: Indian digit
// grouping for rupees (₹1,00,000.00), international grouping for pesos
// (₱100,000.00). Exact: integer arithmetic only.
func Format(c Currency, minor int64) string {
	sign := ""
	if minor < 0 {
		sign = "-"
		minor = -minor
	}
	whole := strconv.FormatInt(minor/100, 10)
	return fmt.Sprintf("%s%s%s.%02d", sign, c.Symbol(), group(whole, c == INR), minor%100)
}

func group(digits string, indian bool) string {
	if len(digits) <= 3 {
		return digits
	}
	head, tail := digits[:len(digits)-3], digits[len(digits)-3:]
	step := 3
	if indian {
		step = 2
	}
	var parts []string
	for len(head) > step {
		parts = append([]string{head[len(head)-step:]}, parts...)
		head = head[:len(head)-step]
	}
	parts = append([]string{head}, parts...)
	return strings.Join(parts, ",") + "," + tail
}

// Money is an amount with the currency it is in, as the views hand it to the
// interface: the exact minor units and the printed text, so the browser never
// does money arithmetic or formatting of its own.
type Money struct {
	Minor    int64
	Currency Currency
}

// MarshalJSON writes {"minor": 1234, "text": "₹12.34"}.
func (m Money) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Minor int64  `json:"minor"`
		Text  string `json:"text"`
	}{m.Minor, Format(m.Currency, m.Minor)})
}

// Percent works out part/whole as a percentage to one decimal place, rounding
// half away from zero, in integer arithmetic. ok is false when whole is nought,
// because a margin on nothing billed is not a number.
func Percent(part, whole int64) (text string, ok bool) {
	if whole == 0 {
		return "", false
	}
	// big.Int so a very large total cannot overflow the multiplication.
	num := new(big.Int).Mul(big.NewInt(part), big.NewInt(1000))
	den := big.NewInt(whole)
	neg := num.Sign()*den.Sign() < 0
	num.Abs(num)
	den.Abs(den)
	// round half away from zero: (2*num + den) / (2*den)
	tenths := new(big.Int).Div(new(big.Int).Add(new(big.Int).Lsh(num, 1), den), new(big.Int).Lsh(den, 1)).Int64()
	sign := ""
	if neg && tenths != 0 {
		sign = "-"
	}
	return fmt.Sprintf("%s%d.%d%%", sign, tenths/10, tenths%10), true
}
