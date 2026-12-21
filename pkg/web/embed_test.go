package web

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// source reads one of the page's TypeScript modules (src/), so checks on the
// code don't depend on how the bundler prints it.
func source(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("src", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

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
	if len(refs) < 2 {
		t.Fatalf("expected style.css + app.js, got %v", refs)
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
	css, err := fs.ReadFile(st, "style.css")
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{"style.css": string(css)}
	modules, err := filepath.Glob("src/*.ts")
	if err != nil {
		t.Fatal(err)
	}
	if len(modules) < 9 {
		t.Fatalf("expected the page's modules in src/, got %v", modules)
	}
	for _, m := range modules {
		name := filepath.Base(m)
		texts[name] = source(t, name)
	}
	for name, text := range texts {
		for _, bad := range []string{`"uid muted"`, ".uid {", "uid.slice(", "textContent = e.uid", "textContent = b.uid", "textContent = c.uid"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s still renders uids (%q)", name, bad)
			}
		}
	}
	// Cross-currency transfers: both conversion rates are shown on the form
	// (display-only) and conversion_rates is never put in a request body.
	if !strings.Contains(html, `id="fx-conv"`) {
		t.Error("index.html has no #fx-conv (conversion rates on the transaction form)")
	}
	tx := source(t, "transactions.ts")
	for _, bad := range []string{"payload.conversion_rates", "conversion_rates:"} {
		if strings.Contains(tx, bad) {
			t.Errorf("transactions.ts sends conversion_rates (%q); it is response-only", bad)
		}
	}
	// Calculator amount fields (issue #206): the amount has a keypad.
	if !regexp.MustCompile(`<input id="amount" data-calc="keypad"`).MatchString(html) {
		t.Error("#amount is not a calculator field (data-calc=\"keypad\")")
	}
	// Share (issue #247): transaction rows, balance rows, a balance's page
	// and its transaction rows. Rows share through their actions menu
	// (issues #276 and #285).
	if !strings.Contains(html, `id="bd-share"`) {
		t.Error("index.html has no #bd-share (Share on a balance's page)")
	}
	// balances.ts has two menus with Share: on balance rows and on a
	// balance's transaction rows.
	shareMenu := regexp.MustCompile(`App\.rowMenu\(\{\s*editHref:[^\n]*\n\s*shareInfo:`)
	for name, want := range map[string]int{"balances.ts": 2, "transactions.ts": 1} {
		if got := len(shareMenu.FindAllString(source(t, name), -1)); got < want {
			t.Errorf("%s has %d row actions menu(s) with Share, want %d", name, got, want)
		}
	}
	// Absolute asset paths, so nested page URLs (/x/<uid>/edit) load them.
	if strings.Contains(html, `src="static/`) || strings.Contains(html, `href="static/`) {
		t.Error("relative static path in index.html")
	}
}
