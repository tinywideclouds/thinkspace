package fuzzy_test

import (
	"testing"

	"github.com/tinywideclouds.com/fileindex/internal/fuzzy"
)

func TestFoldAndTokenize_HandlesNearEasternDiacriticsAndHyphens(t *testing.T) {
	got := fuzzy.Tokenize("Šulgi & Ur-Nammu’s Ḫattušili III (nīd qabli)")
	want := []string{"sulgi", "ur", "nammu", "s", "hattusili", "iii", "nid", "qabli"}
	if len(got) != len(want) {
		t.Fatalf("Tokenize length = %d (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("token[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestScoreQuery_RanksTheDeathOfUnamaAboveCodeOfUrNammuAndUnrelatedTexts(t *testing.T) {
	makeDoc := func(title, path, overview string) []fuzzy.WeightedField {
		return []fuzzy.WeightedField{
			{Field: fuzzy.PrepareField(title), Weight: 3.0},
			{Field: fuzzy.PrepareField(path), Weight: 2.2},
			{Field: fuzzy.PrepareField(overview), Weight: 1.0},
		}
	}

	deathDoc := makeDoc(
		"The Death of Ur-Nammu (Ur-Namma A, ETCSL c.2.4.1.1)",
		"sumerian/ur-3/death-of-ur-nammu.md",
		"Royal elegy lamenting Ur-Nammu's descent to the Netherworld.",
	)
	codeDoc := makeDoc(
		"The Code of Ur-Nammu",
		"sumerian/ur-3/code-of-ur-nammu.md",
		"Oldest surviving casuistic law tablet from Ur III.",
	)
	gilgameshDoc := makeDoc(
		"The Death of Gilgamesh",
		"sumerian/gilgamesh/death-of-gilgamesh.md",
		"Sumerian poem from Meturan.",
	)
	unrelatedDoc := makeDoc(
		"Hurrian Hymn No. 6",
		"hurrians/hurrian-hymn-no-6.md",
		"Cuneiform musical notation to Nikkal.",
	)

	query := "The death of Unama"
	deathScore := fuzzy.ScoreQuery(query, deathDoc)
	codeScore := fuzzy.ScoreQuery(query, codeDoc)
	gilgameshScore := fuzzy.ScoreQuery(query, gilgameshDoc)
	unrelatedScore := fuzzy.ScoreQuery(query, unrelatedDoc)

	if deathScore <= 0 {
		t.Fatalf("expected positive fuzzy score for 'The death of Unama', got %f", deathScore)
	}
	if deathScore <= codeScore {
		t.Errorf("expected Death of Ur-Nammu (%f) to outrank Code of Ur-Nammu (%f)", deathScore, codeScore)
	}
	if deathScore <= gilgameshScore {
		t.Errorf("expected Death of Ur-Nammu (%f) to outrank Death of Gilgamesh (%f)", deathScore, gilgameshScore)
	}
	if unrelatedScore != 0 {
		t.Errorf("expected unrelated Hurrian Hymn score to be 0, got %f", unrelatedScore)
	}
}
