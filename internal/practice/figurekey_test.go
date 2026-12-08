package practice

import "testing"

func TestFigureKeyAcceptsUnicodeLetters(t *testing.T) {
	for key, want := range map[string]bool{
		"sat/question_images/Снимок_экрана_2024-12-19_083714.png": true,
		"sat/question_images/plain 1 (2).png":                     true,
		"sat/../etc/passwd":                                       true, // the ".." rule is checked separately in Validate
		"sat/a<b>.png":                                            false,
		"sat/a%2e.png":                                            false,
	} {
		if got := figureKey.MatchString(key); got != want {
			t.Errorf("figureKey(%q) = %v, want %v", key, got, want)
		}
	}
	e := Edit{Figures: []Figure{{Key: "sat/../x.png", Alt: "a"}}}
	if bad := e.Validate("math", "mcq"); bad["figures.0"] == "" {
		t.Errorf("a key with .. must still be rejected: %v", bad)
	}
}
