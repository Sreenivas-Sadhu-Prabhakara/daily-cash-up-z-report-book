// Package cashup is the arithmetic of a day-end close: what the drawer should
// hold, what it does hold, whether the tender-wise sales tie to the POS total,
// and the Z-report and monthly sales book that follow from a finalised day.
//
// Every amount is an integer count of the smallest currency unit — paise in
// India, centavos in the Philippines. No float ever touches money here.
package cashup

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Money is an amount in minor units (paise or centavos).
//
// It travels as a decimal string ("1234.50") in JSON so the data file is
// readable by a person and no client ever has to do decimal arithmetic in
// binary floating point.
type Money int64

// maxMoney keeps every sum a day can produce far inside int64. One hundred
// billion in major units is more than any small business will ring up.
const maxMoney = Money(100_000_000_000 * 100)

// ParseMoney reads "1,234.5", "₹ 1234.50", "PHP 99" or "-12.30" into minor
// units. More than two decimal places is an error rather than a rounding,
// because a cash count is exact.
func ParseMoney(raw string) (Money, error) {
	s := strings.TrimSpace(raw)
	for _, cut := range []string{"₹", "₱", "Rs.", "Rs", "INR", "PHP", "P ", ",", " ", "_"} {
		s = strings.ReplaceAll(s, cut, "")
	}
	if s == "" {
		return 0, nil
	}
	negative := false
	if strings.HasPrefix(s, "-") {
		negative = true
		s = s[1:]
	} else if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		negative = true
		s = s[1 : len(s)-1]
	}
	whole, frac, hasDot := strings.Cut(s, ".")
	if whole == "" && (!hasDot || frac == "") {
		return 0, fmt.Errorf("%q is not an amount", raw)
	}
	if len(frac) > 2 {
		return 0, fmt.Errorf("%q has more than two decimal places", raw)
	}
	for _, part := range []string{whole, frac} {
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, fmt.Errorf("%q is not an amount", raw)
			}
		}
	}
	if whole == "" {
		whole = "0"
	}
	if len(whole) > 14 {
		return 0, fmt.Errorf("%q is too large", raw)
	}
	major, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not an amount", raw)
	}
	for len(frac) < 2 {
		frac += "0"
	}
	minor, _ := strconv.ParseInt(frac, 10, 64) // digits only, checked above
	value := Money(major*100 + minor)
	if value > maxMoney {
		return 0, fmt.Errorf("%q is too large", raw)
	}
	if negative {
		value = -value
	}
	return value, nil
}

// String renders the amount with exactly two decimals and no grouping.
func (m Money) String() string {
	sign := ""
	v := int64(m)
	if v < 0 {
		sign = "-"
		v = -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

// Abs is the magnitude.
func (m Money) Abs() Money {
	if m < 0 {
		return -m
	}
	return m
}

// MarshalJSON writes the amount as a decimal string.
func (m Money) MarshalJSON() ([]byte, error) {
	return json.Marshal(m.String())
}

// UnmarshalJSON accepts a decimal string in major units. A bare JSON number is
// read the same way, from its literal text and never through a float, so
// "12.5" and 12.5 both mean 12.50.
func (m *Money) UnmarshalJSON(raw []byte) error {
	text := strings.TrimSpace(string(raw))
	if text == "null" {
		*m = 0
		return nil
	}
	if strings.HasPrefix(text, `"`) {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		text = s
	}
	parsed, err := ParseMoney(text)
	if err != nil {
		return err
	}
	*m = parsed
	return nil
}

// MulRateBP multiplies by a rate in basis points (1200 = 12%) and rounds half
// away from zero to the nearest minor unit. Integer only.
func (m Money) MulRateBP(bp int64) Money {
	product := int64(m) * bp
	q, r := product/10000, product%10000
	if r >= 5000 {
		q++
	} else if r <= -5000 {
		q--
	}
	return Money(q)
}
