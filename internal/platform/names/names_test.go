package names

import "testing"

func TestSame(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Aziza To'rayeva", "TORAYEVA AZIZA", true},
		{"Aziza Toʻrayeva", "Азиза Тўраева", true},
		{"Dilnoza Karimova", "Karimova Dilnoza Alisherovna", true},
		{"Shahzoda Rahmatova", "Шахзода Рахматова", true},
		// Another person, or not sure: a person decides.
		{"Dilnoza Karimova", "Dilnoza Karimov", false},
		{"Hasan Karimov", "Husan Karimov", false},
		{"Dilnoza Karimova", "Dilnoza", false},
		{"Dilnoza", "Dilnoza", false},
		{"A. Karimov", "B. Karimov", false},
		{"Dilnoza Karimova", "Dilnoza Karimova 2", false},
		{"Dilnoza Karimova", "Dilnoza Karimova Aliyeva", false},
		{"", "", false},
	} {
		if got := Same(c.a, c.b); got != c.want {
			t.Errorf("Same(%q, %q) = %v (%v, %v)", c.a, c.b, got, Words(c.a), Words(c.b))
		}
		if Same(c.a, c.b) != Same(c.b, c.a) {
			t.Errorf("Same(%q, %q) depends on the order", c.a, c.b)
		}
	}
}
