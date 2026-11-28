package version

import "testing"

func TestParseValid(t *testing.T) {
	for _, s := range []string{"1", "0.12", "8.30.1", "26.0.5.1", "2024.01.05", "20240105"} {
		v, err := Parse(s)
		if err != nil {
			t.Fatalf("Parse(%q): %v", s, err)
		}
		if v.String() != s {
			t.Errorf("String() = %q, want %q", v.String(), s)
		}
	}
}

// AC4
func TestParseInvalid(t *testing.T) {
	for _, s := range []string{"", "v1.0", "go1.27.4", "1.", ".1", "1..2", "1.2.3.4.5", "1.0-rc1",
		"1.0+x", " 1.0", "1.0\n", "1.27.4; rm -rf /", "../x", "1/2", "-1", "1234567890", "١.٢"} {
		if v, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) = %v, want error", s, v)
		}
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.27", "1.27.0", 0}, {"1.9", "1.10", -1}, {"2", "1.999.999", 1},
		{"1.0.0.1", "1.0.0", 1}, {"1.05", "1.5", 0},
	} {
		a, errA := Parse(c.a)
		b, errB := Parse(c.b)
		if errA != nil || errB != nil {
			t.Fatal(errA, errB)
		}
		if got := a.Compare(b); got != c.want {
			t.Errorf("%s vs %s = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := b.Compare(a); got != -c.want {
			t.Errorf("%s vs %s = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"1.27.4", "0.12", "1.0-rc1", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := Parse(s)
		if err != nil {
			return
		}
		if v.String() != s || v.Compare(v) != 0 {
			t.Fatalf("round trip of %q failed", s)
		}
		for _, r := range s {
			if r != '.' && (r < '0' || r > '9') {
				t.Fatalf("accepted %q", s)
			}
		}
	})
}
