package claims

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Paise is an amount of Indian rupees held as whole paise. There is no binary
// floating point anywhere in the money path: amounts are parsed from text
// straight into paise and only ever added and subtracted as integers.
type Paise int64

// maxRupeeDigits caps the rupee part at ₹99,99,99,99,99,999 so that no sum of
// a realistic register can overflow int64.
const maxRupeeDigits = 13

var (
	plainDigits   = regexp.MustCompile(`^[0-9]+$`)
	international = regexp.MustCompile(`^[0-9]{1,3}(,[0-9]{3})+$`)          // 100,000 · 1,234,567
	indian        = regexp.MustCompile(`^[0-9]{1,2}(,[0-9]{2})*,[0-9]{3}$`) // 1,00,000 · 12,34,567
)

// ParseRupees reads an amount typed in rupees: "125000", "1,25,000",
// "125,000.50", "₹ 1,25,000.5". A comma is accepted only as a well-formed
// thousands separator in Indian or international grouping; anything else —
// a decimal comma such as "80,50", a misplaced group such as "1,00,00" — is
// refused with the text that was typed, never read as a different number.
// More than two decimal places is refused rather than rounded.
func ParseRupees(text string) (Paise, error) {
	s := strings.TrimSpace(text)
	s = strings.TrimPrefix(s, "₹")
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("no amount was typed")
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("%q is negative: amounts here are never below nought", text)
	}
	whole, frac, hasDot := strings.Cut(s, ".")
	if hasDot && strings.Contains(frac, ".") {
		return 0, fmt.Errorf("%q has more than one decimal point", text)
	}
	if whole == "" {
		whole = "0"
	}
	switch {
	case plainDigits.MatchString(whole):
	case strings.Contains(whole, ","):
		if !international.MatchString(whole) && !indian.MatchString(whole) {
			return 0, fmt.Errorf("%q: the commas are not in thousands groups (write 1,25,000 or 125,000, and use a point for paise)", text)
		}
		whole = strings.ReplaceAll(whole, ",", "")
	default:
		return 0, fmt.Errorf("%q is not an amount in rupees", text)
	}
	if hasDot {
		if frac == "" || !plainDigits.MatchString(frac) {
			return 0, fmt.Errorf("%q: put digits after the decimal point", text)
		}
		if len(frac) > 2 {
			return 0, fmt.Errorf("%q has more than two decimal places; rupees have paise, not smaller", text)
		}
	}
	whole = strings.TrimLeft(whole, "0")
	if len(whole) > maxRupeeDigits {
		return 0, fmt.Errorf("%q is larger than this tool will hold", text)
	}
	rupees := int64(0)
	if whole != "" {
		var err error
		rupees, err = strconv.ParseInt(whole, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%q is not an amount in rupees", text)
		}
	}
	paise := int64(0)
	if hasDot {
		for len(frac) < 2 {
			frac += "0"
		}
		paise, _ = strconv.ParseInt(frac, 10, 64)
	}
	return Paise(rupees*100 + paise), nil
}

// ParseOptionalRupees is ParseRupees where an empty field means nought.
func ParseOptionalRupees(text string) (Paise, error) {
	if strings.TrimSpace(text) == "" {
		return 0, nil
	}
	return ParseRupees(text)
}

// String writes the amount in Indian grouping with two decimals:
// 12345678 paise is "1,23,456.78". A negative amount gets a leading minus.
// The output reads back through ParseRupees unchanged (for non-negative amounts).
func (p Paise) String() string {
	v := int64(p)
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	rupees := strconv.FormatInt(v/100, 10)
	paise := v % 100
	if len(rupees) > 3 {
		head, tail := rupees[:len(rupees)-3], rupees[len(rupees)-3:]
		var groups []string
		for len(head) > 2 {
			groups = append([]string{head[len(head)-2:]}, groups...)
			head = head[:len(head)-2]
		}
		groups = append([]string{head}, groups...)
		rupees = strings.Join(groups, ",") + "," + tail
	}
	return fmt.Sprintf("%s%s.%02d", sign, rupees, paise)
}

// Rupees is String with the rupee sign, for display.
func (p Paise) Rupees() string { return "₹" + p.String() }
