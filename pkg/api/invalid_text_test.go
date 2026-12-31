package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/validate"
)

// Postgres refuses NUL and invalid UTF-8 in text (issue #337). Both must be
// answered as bad input, never as a 500.

// nulJSON is a NUL character as written inside a JSON string.
const nulJSON = `a\u0000b`

// wantFieldError checks a status and that fields has the bad-text message.
func wantFieldError(t *testing.T, label string, code int, body map[string]any, wantCode int, field string) {
	t.Helper()
	fields, _ := body["fields"].(map[string]any)
	if code != wantCode || fields[field] != validate.ErrBadText {
		t.Errorf("%s: %d %v, want %d with fields[%q] = %q", label, code, body, wantCode, field, validate.ErrBadText)
	}
}

func TestNULInTextFieldsIsRejected(t *testing.T) {
	h, _ := newTestServerWithStore(t)
	rec, bal := do(t, h, "POST", "/api/balances", `{"name":"Bank","type":"payment_account","currency":"THB","balance":"100"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("balance: %d %s", rec.Code, rec.Body)
	}
	balUID := bal["uid"].(string)
	cat := defaultCategoryUID(t, h, "expense")
	rec, me := do(t, h, "GET", "/api/auth/me", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("me: %d", rec.Code)
	}
	userPath := "/api/users/" + me["uid"].(string)

	tx := `"amount":"10","currency":"THB","spent_at":"2026-10-06T12:00:00+07:00","balance_uid":"` + balUID + `"`
	withCat := tx + `,"category_uid":"` + cat + `"`
	splits := `"splits":[{"amount":"4","category_uid":"` + cat + `","note":"` + nulJSON + `"},{"amount":"6","category_uid":"` + cat + `"}]`
	rec, created := do(t, h, "POST", "/api/transactions", `{`+withCat+`}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("transaction: %d %s", rec.Code, rec.Body)
	}
	txPath := "/api/transactions/" + created["uid"].(string)
	balBody := func(name, desc string) string {
		return `{"name":"` + name + `","description":"` + desc + `","type":"payment_account","currency":"THB","balance":"100"}`
	}
	catBody := func(name, desc string) string {
		return `{"name":"` + name + `","description":"` + desc + `","type":"expense"}`
	}

	for _, tc := range []struct {
		method, path, body, field string
	}{
		{"POST", "/api/transactions", `{` + withCat + `,"note":"` + nulJSON + `"}`, "note"},
		{"PUT", txPath, `{` + withCat + `,"note":"` + nulJSON + `"}`, "note"},
		{"POST", "/api/transactions", `{` + tx + `,` + splits + `}`, "splits[0].note"},
		{"POST", "/api/transactions", `{` + withCat + `,"import_ref":"` + nulJSON + `"}`, "import_ref"},
		{"POST", "/api/balances", balBody(nulJSON, ""), "name"},
		{"POST", "/api/balances", balBody("x", nulJSON), "description"},
		{"PUT", "/api/balances/" + balUID, balBody(nulJSON, ""), "name"},
		{"POST", "/api/categories", catBody(nulJSON, ""), "name"},
		{"POST", "/api/categories", catBody("x", nulJSON), "description"},
		{"PUT", "/api/categories/" + cat, catBody(nulJSON, ""), "name"},
		{"PUT", userPath, `{"username":"tester","display_name":"` + nulJSON + `"}`, "display_name"},
		{"PATCH", userPath, `{"display_name":"` + nulJSON + `"}`, "display_name"},
		{"POST", "/api/tokens", `{"name":"` + nulJSON + `","scopes":["read"]}`, "name"},
		{"POST", "/api/auth/register", `{"username":"second","password":"pw-12345","display_name":"` + nulJSON + `"}`, "display_name"},
	} {
		rec, body := do(t, h, tc.method, tc.path, tc.body)
		wantFieldError(t, tc.method+" "+tc.path+" "+tc.field, rec.Code, body, http.StatusUnprocessableEntity, tc.field)
	}

	// Fields that have their own format rules: any 4xx will do.
	for _, tc := range []struct{ method, path, body string }{
		{"PATCH", userPath, `{"email":"a\u0000b@example.com"}`},
		{"PATCH", userPath, `{"email":"\"a\u0000b\"@example.com"}`},
		{"PATCH", userPath, `{"username":"` + nulJSON + `"}`},
		{"PATCH", userPath, `{"preferences":{"base_currency":"` + nulJSON + `"}}`},
		{"PUT", userPath + "/preferences", `{"currencies":["` + nulJSON + `"]}`},
		{"PUT", userPath + "/preferences", `{"` + nulJSON + `":1}`},
		{"POST", "/api/auth/register", `{"username":"` + nulJSON + `","password":"pw-12345"}`},
		{"POST", "/api/transactions", `{` + withCat + `,"currency":"` + nulJSON + `"}`},
		{"POST", "/api/transactions", `{` + withCat + `,"type":"` + nulJSON + `"}`},
		{"POST", "/api/transactions", `{` + withCat + `,"status":"` + nulJSON + `"}`},
		{"POST", "/api/transactions", `{` + tx + `,"category_uid":"` + nulJSON + `"}`},
		{"POST", "/api/transactions", `{` + withCat + `,"balance_uid":"` + nulJSON + `"}`},
		{"POST", "/api/transactions", `{` + withCat + `,"type":"transfer","to_balance_uid":"` + nulJSON + `"}`},
		{"POST", "/api/transactions", `{` + withCat + `,"spent_at":"` + nulJSON + `"}`},
		{"GET", "/api/transactions?cursor=%00", ""},
		{"GET", "/api/transactions?type=%00", ""},
		{"GET", "/api/transactions?category_uid=%00", ""},
		{"GET", "/api/transactions?tz=%00&from=2026-10-01", ""},
		{"GET", "/api/categories?type=%00", ""},
		{"GET", "/api/balances?type=%00", ""},
		{"GET", "/api/transactions/%00", ""},
		{"GET", "/api/categories/%ff", ""},
		{"DELETE", "/api/tokens/%00", ""},
		{"GET", "/api/reports/balance-transactions?balance_uid=%00", ""},
		{"GET", "/api/exchange-rates?from=%00&to=%ff", ""},
	} {
		rec, _ := do(t, h, tc.method, tc.path, tc.body)
		if rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("%s %s %s: %d %s, want 4xx", tc.method, tc.path, tc.body, rec.Code, rec.Body)
		}
	}
}

func TestSearchRejectsBadText(t *testing.T) {
	h := newTestServer(t)
	for _, q := range []string{"%00", "a%00b", "%ff", "coffee+%c3"} {
		rec, body := do(t, h, "GET", "/api/transactions?q="+q, "")
		wantFieldError(t, "q="+q, rec.Code, body, http.StatusBadRequest, "q")
	}
}

// One bad item must fail on its own in a non-atomic batch (issue #358).
func TestBulkNULFailsOnlyThatItem(t *testing.T) {
	h := newTestServer(t)
	cat := defaultCategoryUID(t, h, "expense")
	rec, bal := do(t, h, "POST", "/api/balances", `{"name":"Bank","type":"payment_account","currency":"THB","balance":"100"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("balance: %d %s", rec.Code, rec.Body)
	}
	item := func(note string) string {
		return `{"balance_uid":"` + bal["uid"].(string) + `","amount":"10","currency":"THB","spent_at":"2026-10-06T12:00:00+07:00","category_uid":"` + cat + `","note":"` + note + `"}`
	}
	rec, body := do(t, h, "POST", "/api/transactions/bulk",
		`{"atomic":false,"transactions":[`+item("ok")+`,`+item(nulJSON)+`,`+item("also ok")+`]}`)
	if rec.Code != http.StatusOK || body["created"] != 2.0 || body["failed"] != 1.0 {
		t.Fatalf("bulk: %d %s", rec.Code, rec.Body)
	}
	bad := body["results"].([]any)[1].(map[string]any)
	fields, _ := bad["error"].(map[string]any)["fields"].(map[string]any)
	if fields["note"] != validate.ErrBadText {
		t.Errorf("item 1: %v", bad)
	}
}

// A login name Postgres cannot take is just an unknown account: the same 401,
// counted by the throttle like any other.
func TestLoginBadTextUsername(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	c := &authClient{t: t, h: srv.Router()}
	if rec := c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil); rec.Code != 201 {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	unknown := c.req("POST", "/api/auth/login", `{"username":"nobody","password":"wrong-pass"}`, nil)
	for _, name := range []string{nulJSON, `nat\u0000`} {
		body := `{"username":"` + name + `","password":"pw-12345"}`
		var codes []string
		for i := 0; i < 30; i++ {
			rec := c.req("POST", "/api/auth/login", body, nil)
			if rec.Code == http.StatusTooManyRequests {
				break
			}
			if rec.Code != http.StatusUnauthorized || rec.Body.String() != unknown.Body.String() {
				t.Fatalf("%s: %d %s, want the unknown-user answer %s", name, rec.Code, rec.Body, unknown.Body)
			}
			codes = append(codes, rec.Result().Status)
		}
		if rec := c.req("POST", "/api/auth/login", body, nil); rec.Code != http.StatusTooManyRequests ||
			!strings.Contains(rec.Body.String(), "throttled") {
			t.Errorf("%s: not throttled after %d attempts: %d", name, len(codes), rec.Code)
		}
	}
}
