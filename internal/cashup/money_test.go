package cashup

import (
	"encoding/json"
	"testing"
)

func TestParseMoney(t *testing.T) {
	good := map[string]Money{
		"0": 0, "": 0, "12": 1200, "12.5": 1250, "12.05": 1205, ".5": 50, "1,23,456.78": 12345678,
		"₹ 500": 50000, "₱1,000.25": 100025, "-3.10": -310, "(4.00)": -400, "PHP 99": 9900, "Rs. 7": 700,
	}
	for in, want := range good {
		got, err := ParseMoney(in)
		if err != nil || got != want {
			t.Errorf("ParseMoney(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"1.234", "abc", "1.2.3", "12e3", "-", ".", "1-2", "999999999999999"} {
		if _, err := ParseMoney(in); err == nil {
			t.Errorf("ParseMoney(%q) accepted", in)
		}
	}
}

func TestMoneyString(t *testing.T) {
	for m, want := range map[Money]string{0: "0.00", 5: "0.05", 1250: "12.50", -310: "-3.10", -5: "-0.05"} {
		if got := m.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", m, got, want)
		}
	}
}

func TestMoneyJSONRoundTrip(t *testing.T) {
	var v struct {
		A Money  `json:"a"`
		B Money  `json:"b"`
		C *Money `json:"c"`
	}
	if err := json.Unmarshal([]byte(`{"a":"1,234.56","b":0.1,"c":null}`), &v); err != nil {
		t.Fatal(err)
	}
	if v.A != 123456 || v.B != 10 || v.C != nil {
		t.Fatalf("got %+v", v)
	}
	raw, _ := json.Marshal(v)
	if string(raw) != `{"a":"1234.56","b":"0.10","c":null}` {
		t.Fatalf("marshal = %s", raw)
	}
	if err := json.Unmarshal([]byte(`{"a":"1.001"}`), &v); err == nil {
		t.Fatal("three decimals accepted")
	}
}

func TestMulRateBP(t *testing.T) {
	cases := []struct {
		m    Money
		bp   int64
		want Money
	}{
		{100000, 500, 5000},  // 1000.00 × 5% = 50.00
		{10010, 500, 501},    // 100.10 × 5% = 5.005 → 5.01 (half up)
		{10009, 500, 500},    // 5.0045 → 5.00
		{89286, 1200, 10714}, // 892.86 × 12% = 107.1432
		{-10010, 500, -501},  // half away from zero
		{12345, 0, 0},
	}
	for _, c := range cases {
		if got := c.m.MulRateBP(c.bp); got != c.want {
			t.Errorf("%d × %dbp = %d, want %d", c.m, c.bp, got, c.want)
		}
	}
}

func TestPct(t *testing.T) {
	for bp, want := range map[int64]string{500: "5%", 1200: "12%", 1250: "12.5%", 1225: "12.25%", 0: "0%"} {
		if got := pct(bp); got != want {
			t.Errorf("pct(%d) = %q, want %q", bp, got, want)
		}
	}
}
