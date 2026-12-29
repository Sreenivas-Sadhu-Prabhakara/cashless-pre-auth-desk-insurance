package claims

import "testing"

// Risk: a typed amount read as a different number.
func TestParseRupeesAcceptsBothGroupings(t *testing.T) {
	cases := map[string]Paise{
		"125000":          12500000,
		"1,25,000":        12500000,
		"125,000":         12500000,
		"1,000":           100000,
		"12,34,567.89":    123456789,
		"1,234,567.89":    123456789,
		"₹ 1,25,000.5":    12500050,
		" 0.05 ":          5,
		".75":             75,
		"99,99,99,999.99": 99999999999,
		"12,34,56,789":    1234567890 * 10,
	}
	for in, want := range cases {
		got, err := ParseRupees(in)
		if err != nil || got != want {
			t.Errorf("ParseRupees(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}

func TestParseRupeesRefusesMisplacedCommas(t *testing.T) {
	for _, in := range []string{"1,5", "80,50", "1,00,00", "1,0000", "12,3456", ",100", "100,", "1,,000", "1.234", "1.2.3", "10.", "-500", "abc", "", "1 000", "1e5"} {
		if got, err := ParseRupees(in); err == nil {
			t.Errorf("ParseRupees(%q) = %d, want it refused", in, got)
		}
	}
}

func TestParseRupeesNamesWhatWasTyped(t *testing.T) {
	_, err := ParseRupees("1,00,00")
	if err == nil || !contains(err.Error(), "1,00,00") {
		t.Fatalf("error should quote the input, got %v", err)
	}
}

// Every amount the tool writes must read back through its own parser.
func TestFormatRoundTrips(t *testing.T) {
	for _, p := range []Paise{0, 5, 99, 100, 100000, 12345678, 10000000, 123456789012, 9999999999} {
		s := p.String()
		back, err := ParseRupees(s)
		if err != nil || back != p {
			t.Errorf("%d formats as %q which reads back as %d, %v", p, s, back, err)
		}
	}
	if got := Paise(12345678).String(); got != "1,23,456.78" {
		t.Errorf("Indian grouping: got %q", got)
	}
	if got := Paise(-150).String(); got != "-1.50" {
		t.Errorf("negative: got %q", got)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && (s[:len(sub)] == sub || contains(s[1:], sub)))
}
