package satresults

import "testing"

func TestNameKey(t *testing.T) {
	for _, c := range [][2]string{
		{"Nodirbek Abdurakhmonov", "NODIRBEK ABDURAHMONOV"},
		{"Xilola Mahkamboyeva", "Khilola Makhkamboyeva"},
		{"Jasur Shuxratovich Qodirov", "qodirov jasur"},
		{"Ulug'bek Nazarqulov", "Ulugbek Nazarqulov"},
		{"Шахноза Эргашева", "Shaxnoza Ergasheva"},
	} {
		if NameKey(c[0]) == "" || len(NewDirectory([]Person{{ID: 1, Name: c[1]}}).Find(c[0], 1, sure)) != 1 {
			t.Errorf("%q and %q should be the same student", c[0], c[1])
		}
	}
	if !alike("Gulnoza M Ruzimova", "GULNOZA ROZIMOVA") || alike("Gulnoza Ruzimova", "Malika Sodiqova") || alike("", "Malika Sodiqova") {
		t.Error("alike")
	}
}

func TestFind(t *testing.T) {
	dir := NewDirectory([]Person{
		{ID: 1, Name: "JAMSHID AXROROV"},
		{ID: 2, Name: "JAHONGIR XAMIDOV"},
		{ID: 3, Name: "Muhammadyusuf Ortiqov"},
		{ID: 4, Name: "Nilufar Bekmurodova"},
	})
	got := dir.Find("Jamshid Akhrorov", 3, floor)
	if len(got) == 0 || got[0].ID != 1 || got[0].Score < sure {
		t.Fatalf("misspelt: %+v", got)
	}
	if got := dir.Find("Muhammad Yusuf Ortiqov", 1, floor); len(got) != 1 || got[0].ID != 3 || got[0].Score < sure {
		t.Errorf("one word or two: %+v", got)
	}
	if got := dir.Find("Nilufar", 1, sure); len(got) != 0 {
		t.Errorf("a first name alone isn't a student: %+v", got)
	}
	if got := dir.Find("Sherzod Polvonov", 1, floor); len(got) != 0 {
		t.Errorf("nobody alike: %+v", got)
	}
}
