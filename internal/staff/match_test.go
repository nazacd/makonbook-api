package staff

import "testing"

// Names on the list against HolliHop's: in either order, in capitals, in
// the Latin alphabet's other spellings; a phone in common only with
// surnames that agree. The names are made up.
func TestNames(t *testing.T) {
	for _, c := range []struct {
		a, b        string
		exact, near bool
	}{
		{"KAMRON YUSUPOV", "Yusupov Kamron", true, true},
		{"NODIRA HOLMATOVA", "Nodira Xolmatova", false, true},
		{"ANVAR KHUSANOV", "Anvar Xusanov", false, true},
		{"SHERALI G‘OZIYEV", "Sherali Goziev", false, true},
		{"BOTIR UMAROV", "Botir Umarova", false, false},
		{"BOTIR", "Botir Umarov", false, false},
		{"", "", false, false},
	} {
		exact, near := sameName(c.a, c.b)
		if exact != c.exact || near != c.near {
			t.Errorf("sameName(%q, %q) = %v, %v; want %v, %v", c.a, c.b, exact, near, c.exact, c.near)
		}
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"SARDORBEK TOLIBOV", "Tolibekov Sardor", true},      // the surnames start alike
		{"OYBEK TOJIBOYEV", "Oybek Tojiboyeva", true},        // one letter more
		{"BAHROM TOSHPULATOV", "Bahromjon Tohpulatov", true}, // a misspelt surname, the first names alike
		{"JAMSHID ORIPOV", "Jamshid Temirov", false},         // the same first name only
		{"AZAMAT YULDASHEV", "Rustam Mahkamov", false},       // a mentor's number
	} {
		if got := namesAgree(c.a, c.b); got != c.want {
			t.Errorf("namesAgree(%q, %q) = %v", c.a, c.b, got)
		}
	}
	for _, c := range []struct{ name, first, last string }{
		{"Yusupov Kamron", "Kamron", "Yusupov"},
		{"Kamron Yusupov", "Kamron", "Yusupov"},
		{"Nodira Holmatova", "Nodira", "Holmatova"},
		{"Ali Vali", "Ali", "Vali"},
		{"Muhammad Ali Karimov", "Muhammad Ali", "Karimov"},
		{"Solo", "Solo", ""},
		{"Rahimov Shahzoda", "Shahzoda", "Rahimov"},
		{"Shahzoda Rahimzoda", "Shahzoda", "Rahimzoda"},
		{"Rahimzoda Botir", "Botir", "Rahimzoda"},
	} {
		if f, l := splitName(c.name); f != c.first || l != c.last {
			t.Errorf("splitName(%q) = %q, %q", c.name, f, l)
		}
	}
	for in, want := range map[string]string{
		"KAMRON YUSUPOV":     "Kamron Yusupov",
		"XO‘JAYEV  O‘TKIR":   "Xo‘jayev O‘tkir",
		"ABDULLA-ZODA BOTIR": "Abdulla-Zoda Botir",
		"Kamron yusupov":     "Kamron yusupov",
	} {
		if got := displayName(in); got != want {
			t.Errorf("displayName(%q) = %q", in, got)
		}
	}
	if !isCleaner("CLEANER") || isCleaner("SALES MANAGER") || !isSupport(" academic support / full") || isSupport("OPERATOR INTERN") {
		t.Error("positions")
	}
}
