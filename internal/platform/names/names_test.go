package names

import "testing"

func TestSame(t *testing.T) {
	for _, c := range []struct {
		a, b Name
		want bool
	}{
		// Surely one person: case, spaces, apostrophes, Latin and Cyrillic.
		{Name{"Aziza", "To'rayeva"}, Name{" AZIZA ", "TOʻRAYEVA"}, true},
		{Name{"Aziza", "To'rayeva"}, Name{"Азиза", "Тўраева"}, true},
		{Name{"Yelena", "Yusupova"}, Name{"Елена", "Юсупова"}, true},
		{Name{"Muhammad  Yusuf", "Karimov"}, Name{"Muhammad Yusuf", "karimov"}, true},
		{Name{"Umid", "Karimov Olimovich"}, Name{"УМИД", "Каримов Олимович"}, true},
		{Name{"Umid", "Karimov Olimovich"}, Name{"Umid", "Karimov Olimovich"}, true},
		// The review's: a person decides.
		{Name{"Umid", "Karimov Olimovich"}, Name{"Umid", "Karimov Botirovich"}, false},
		{Name{"Umid Olimovich", "Karimov"}, Name{"Umid Botirovich", "Karimov"}, false},
		{Name{"Akmal", "Rustam"}, Name{"Rustam", "Akmal"}, false},
		{Name{"Anna", "Pak"}, Name{"Anya", "Pak"}, false},
		{Name{"Maria", "Pak"}, Name{"Mara", "Pak"}, false},
		{Name{"Sofia", "Pak"}, Name{"Sofa", "Pak"}, false},
		{Name{"Dona", "Pak"}, Name{"Donna", "Pak"}, false},
		{Name{"Wahid", "Karimov"}, Name{"Shahid", "Karimov"}, false},
		{Name{"Hasan", "Karimov"}, Name{"Husan", "Karimov"}, false},
		{Name{"Dilnoza", "Karimova"}, Name{"Dilnoza", "Karimov"}, false},
		{Name{"Said", "Karimov"}, Name{"Saida", "Karimov"}, false},
		{Name{"Nodir", "Karim"}, Name{"Nodira", "Karim"}, false},
		// Not sure either.
		{Name{"Umid", "Karimov"}, Name{"Umid", "Karimov Olimovich"}, false},
		{Name{"Khurshida", "Aliyeva"}, Name{"Xurshida", "Aliyeva"}, false},
		{Name{"Aziza", "Torayeva"}, Name{"Aziza", "Toraeva"}, false},
		{Name{"Dilnoza", "Karimova"}, Name{"Dilnoza", "Karimova 2"}, false},
		{Name{"Dilnoza Karimova", ""}, Name{"Dilnoza Karimova", ""}, false},
		{Name{".", "Karimova"}, Name{".", "Karimova"}, false},
		{Name{"Әли", "Karim"}, Name{"Іли", "Karim"}, false},
	} {
		if got := Same(c.a, c.b); got != c.want {
			t.Errorf("Same(%v, %v) = %v: %q %q, %q %q", c.a, c.b, got, plain(c.a.First), plain(c.a.Last), plain(c.b.First), plain(c.b.Last))
		}
		if Same(c.a, c.b) != Same(c.b, c.a) {
			t.Errorf("Same(%v, %v) depends on the order", c.a, c.b)
		}
	}
}
