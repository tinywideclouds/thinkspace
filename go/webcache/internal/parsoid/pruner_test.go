package parsoid_test

import (
	"strings"
	"testing"

	"github.com/tinywideclouds.com/webcache/internal/parsoid"
)

func TestPruner_ProducesCleanAttributeFreeHTMLAndDropsNoise(t *testing.T) {
	sample := `<!DOCTYPE html><html><body>
<section data-mw-section-id="0">
  <div class="shortdescription">Ancient Sumerian text</div>
  <table class="infobox"><tr><th>Period</th><td>Early Dynastic IIIa</td></tr></table>
  <p about="#mwt1" data-mw='{"parts":[]}'>The <b class="loud">Instructions of Shuruppak</b><sup class="mw-ref"><a href="#cite_note-1">[1]</a></sup> are <span class="plain">Sumerian</span> <a rel="mw:WikiLink" href="./Sumerian_literature">wisdom literature</a>.</p>
</section>
<section data-mw-section-id="1">
  <h2 id="Manuscript_witnesses" data-mw-anchor="1">Manuscript witnesses</h2>
  <table class="wikitable sortable">
    <tr><th colspan="2"> Abu Salabikh </th></tr>
  </table>
</section>
<section data-mw-section-id="2">
  <h2 id="References">References</h2>
  <div class="mw-references-wrap"><ol class="references"><li>Alster 2005</li></ol></div>
</section>
</body></html>`

	pruner := parsoid.NewPruner()
	sections, err := pruner.Prune([]byte(sample), parsoid.PruneOptions{})
	if err != nil {
		t.Fatalf("Prune failed: %v", err)
	}
	if len(sections) != 2 {
		t.Fatalf("expected 2 pruned sections, got %d", len(sections))
	}

	leadHTML := sections[0].CleanHTML
	for _, forbidden := range []string{"data-mw", "about=", "class=", "span", "<a", "[1]", "Early Dynastic"} {
		if strings.Contains(leadHTML, forbidden) {
			t.Errorf("expected %q stripped from pruned HTML, got:\n%s", forbidden, leadHTML)
		}
	}
	if !strings.Contains(leadHTML, "<p>The <b>Instructions of Shuruppak</b> are Sumerian wisdom literature.</p>") {
		t.Errorf("unexpected pruned Lead HTML:\n%s", leadHTML)
	}

	sec1HTML := sections[1].CleanHTML
	if !strings.Contains(sec1HTML, `<h2 id="Manuscript_witnesses">Manuscript witnesses</h2>`) || !strings.Contains(sec1HTML, `<th colspan="2">`) {
		t.Errorf("expected heading id and table colspan preserved in CleanHTML, got:\n%s", sec1HTML)
	}
}
