package web

import (
	"io/fs"
	"maps"
	"os"
	"regexp"
	"strings"
	"testing"
)

// sources reads the page's TypeScript modules by their path in src/, so checks
// on the code don't depend on how the bundler prints it.
func sources(t *testing.T) map[string]string {
	t.Helper()
	modules := map[string]string{}
	src := os.DirFS("src")
	err := fs.WalkDir(src, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		b, err := fs.ReadFile(src, name)
		modules[name] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return modules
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
	modules := sources(t)
	texts := map[string]string{"style.css": string(css)}
	maps.Copy(texts, modules)
	rendersUID := regexp.MustCompile(`"uid muted"|\.uid \{|uid\.slice\(|textContent = [\w.]*\buid;`)
	for name, text := range texts {
		if bad := rendersUID.FindString(text); bad != "" {
			t.Errorf("%s still renders uids (%q)", name, bad)
		}
	}
	// Cross-currency transfers: both conversion rates are shown on the form
	// (display-only) and conversion_rates is never put in a request body.
	if !strings.Contains(html, `id="fx-conv"`) {
		t.Error("index.html has no #fx-conv (conversion rates on the transaction form)")
	}
	for name, text := range modules {
		if !strings.HasPrefix(name, "pages/transactions/") {
			continue
		}
		for _, bad := range []string{"payload.conversion_rates", "conversion_rates:"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s sends conversion_rates (%q); it is response-only", name, bad)
			}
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
	shareMenu := regexp.MustCompile(`rowMenu\(\{\s*editHref:[^\n]*\n\s*shareInfo:`)
	for _, name := range []string{"pages/transactions/list/row.ts", "pages/balances/list.ts", "pages/balances/detail.ts"} {
		if !shareMenu.MatchString(modules[name]) {
			t.Errorf("%s has no row actions menu with Share", name)
		}
	}
	// Absolute asset paths, so nested page URLs (/x/<uid>/edit) load them.
	if strings.Contains(html, `src="static/`) || strings.Contains(html, `href="static/`) {
		t.Error("relative static path in index.html")
	}
}
