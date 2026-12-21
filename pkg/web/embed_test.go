package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// The embedded page must reference only assets that exist, and contain one
// view per route the client router knows about.
func TestEmbeddedAssets(t *testing.T) {
	st := Static()
	index, err := fs.ReadFile(st, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(index)
	refs := regexp.MustCompile(`(?:src|href)="/static/([^"]+)"`).FindAllStringSubmatch(html, -1)
	if len(refs) < 5 {
		t.Fatalf("expected style.css + 4 scripts, got %v", refs)
	}
	for _, m := range refs {
		if _, err := fs.Stat(st, m[1]); err != nil {
			t.Errorf("index.html references missing asset %s", m[1])
		}
	}
	for _, id := range []string{
		"view-transactions", "view-transaction-form",
		"view-balances", "view-balance-form",
		"view-categories", "view-category-form", "view-settings", "view-reports", "view-notfound",
		"tx-add-btn", "b-add-btn", "c-add-btn",
	} {
		if !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("index.html has no #%s", id)
		}
	}
	// Uids are identifiers only; nothing renders them as visible text.
	for _, name := range []string{"router.js", "transactions.js", "balances.js", "categories.js", "settings.js", "reports.js", "multiselect.js", "style.css"} {
		b, err := fs.ReadFile(st, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{`"uid muted"`, ".uid {", "uid.slice(", "textContent = e.uid", "textContent = b.uid", "textContent = c.uid"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s still renders uids (%q)", name, bad)
			}
		}
	}
	// Cross-currency transfers: both conversion rates are shown on the form
	// (display-only) and conversion_rates is never put in a request body.
	if !strings.Contains(html, `id="fx-conv"`) {
		t.Error("index.html has no #fx-conv (conversion rates on the transaction form)")
	}
	tx, err := fs.ReadFile(st, "transactions.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"payload.conversion_rates", "conversion_rates:"} {
		if strings.Contains(string(tx), bad) {
			t.Errorf("transactions.js sends conversion_rates (%q); it is response-only", bad)
		}
	}
	// Calculator amount fields (issue #206): calc.js loads before
	// transactions.js (which sets App.calcScale) and the amount has a keypad.
	if i, j := strings.Index(html, `src="/static/calc.js"`), strings.Index(html, `src="/static/transactions.js"`); i < 0 || i > j {
		t.Error("index.html must load calc.js before transactions.js")
	}
	if !regexp.MustCompile(`<input id="amount" data-calc="keypad"`).MatchString(html) {
		t.Error("#amount is not a calculator field (data-calc=\"keypad\")")
	}
	// Share (issue #247): transaction rows, balance rows, a balance's page
	// and its transaction rows. Rows share through their actions menu
	// (issues #276 and #285).
	if !strings.Contains(html, `id="bd-share"`) {
		t.Error("index.html has no #bd-share (Share on a balance's page)")
	}
	bal, err := fs.ReadFile(st, "balances.js")
	if err != nil {
		t.Fatal(err)
	}
	// balances.js has two menus with Share: on balance rows and on a
	// balance's transaction rows.
	shareMenu := regexp.MustCompile(`App\.rowMenu\(\{\s*editHref:[^\n]*\n\s*shareInfo:`)
	for name, want := range map[string]int{"balances.js": 2, "transactions.js": 1} {
		src := string(tx)
		if name == "balances.js" {
			src = string(bal)
		}
		if got := len(shareMenu.FindAllString(src, -1)); got < want {
			t.Errorf("%s has %d row actions menu(s) with Share, want %d", name, got, want)
		}
	}
	// Absolute asset paths, so nested page URLs (/x/<uid>/edit) load them.
	if strings.Contains(html, `src="static/`) || strings.Contains(html, `href="static/`) {
		t.Error("relative static path in index.html")
	}
}
