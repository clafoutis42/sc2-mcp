package domain

import "testing"

func TestNormalizeName(t *testing.T) {
	cases := map[string]string{
		"&lt;ABC&gt;<sp/>PlayerTwo": "playertwo",
		"[ABC] PlayerTwo":           "playertwo",
		" playertwo ":               "playertwo",
		"정윤종":                       "정윤종",
		// Exact format stored by the s2prot parser (clan tag kept, unescaped).
		"<CLAN>PlayerOne": "playerone",
		"<VNGRĐ>Insane":   "insane",
		"<ABC><sp/>Name":  "name",
		"&lt;ABC&gt;Name": "name",
		"ÉLAZER":          "élazer",
		"":                "",
	}
	for in, want := range cases {
		if got := NormalizeName(in); got != want {
			t.Errorf("NormalizeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchesAny(t *testing.T) {
	mine := []string{"playerthree", "[XYZ] Alt"}
	if !MatchesAny("<TAG2>playerthree", mine) {
		t.Error("clan-tagged name should match")
	}
	if !MatchesAny("ALT", mine) {
		t.Error("bracket-tagged configured name should match case-insensitively")
	}
	if MatchesAny("playerthree2", mine) {
		t.Error("different name must not match")
	}
	if MatchesAny("anyone", nil) {
		t.Error("no configured names must match nothing")
	}
	if MatchesAny("", []string{""}) {
		t.Error("empty names must never match")
	}
}
