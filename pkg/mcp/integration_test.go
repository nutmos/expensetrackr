package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/nutmos/expensetrackr/pkg/api"
	"github.com/nutmos/expensetrackr/pkg/auth"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/store/storetest"
	"github.com/nutmos/expensetrackr/pkg/user"
)

func init() { auth.BcryptCost = 4 }

// liveAPI starts the real API on a fresh test database with one user and
// returns its URL and a token of each scope. Skipped without Postgres.
func liveAPI(t *testing.T, opts ...func(*api.Server)) (baseURL, writeTok, readTok string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	st := storetest.Open(t)
	ctx := context.Background()
	hash, err := auth.HashPassword("pw-12345")
	if err != nil {
		t.Fatal(err)
	}
	name := "alice"
	u := user.User{Username: &name, DisplayName: "Alice"}
	if err := st.RegisterUser(ctx, &u, hash, true); err != nil {
		t.Fatal(err)
	}
	newTok := func(scopes ...string) string {
		plain, prefix, err := auth.NewAPIToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := st.CreateAPIToken(ctx, &store.APIToken{UserUID: u.UID.String(), Name: "mcp " + scopes[0], Prefix: prefix, TokenHash: auth.HashToken(plain), Scopes: scopes}); err != nil {
			t.Fatal(err)
		}
		return plain
	}
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}
	server := &api.Server{Store: st, Static: static}
	for _, o := range opts {
		o(server)
	}
	srv := httptest.NewServer(server.Router())
	t.Cleanup(srv.Close)
	return srv.URL, newTok("read", "write"), newTok("read")
}

// callTool runs one tools/call and returns the text and isError.
func callTool(t *testing.T, s *Server, name string, args any) (string, bool) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	resps := rpc(t, s, string(b))
	r := resps[0]["result"].(map[string]any)
	return r["content"].([]any)[0].(map[string]any)["text"].(string), r["isError"] == true
}

func mustCall(t *testing.T, s *Server, name string, args any) map[string]any {
	t.Helper()
	text, isErr := callTool(t, s, name, args)
	if isErr {
		t.Fatalf("%s: %s", name, text)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("%s: %v in %s", name, err, text)
	}
	return m
}

// setupRecords creates two balances and an expense category over HTTP.
// postRecord creates a record through the API and returns its uid.
func postRecord(t *testing.T, base, tok, path, body string) string {
	t.Helper()
	req, _ := http.NewRequest("POST", base+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(res.Body).Decode(&m)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("POST %s: %d %v", path, res.StatusCode, m)
	}
	return m["uid"].(string)
}

func setupRecords(t *testing.T, base, tok string) (wallet, card, food string) {
	t.Helper()
	post := func(path, body string) string { return postRecord(t, base, tok, path, body) }
	wallet = post("/api/balances", `{"name":"Wallet","type":"payment_account","currency":"THB","balance":"1000"}`)
	card = post("/api/balances", `{"name":"Card","type":"credit_card","currency":"THB","debt":"0","limit":"50000"}`)
	food = post("/api/categories", `{"name":"Food","type":"expense"}`)
	return
}

func balanceOf(t *testing.T, s *Server, uid string) string {
	t.Helper()
	list := mustCall(t, s, "list_balances", map[string]any{})
	for _, b := range list["balances"].([]any) {
		if m := b.(map[string]any); m["uid"] == uid {
			if m["balance"] != nil {
				return m["balance"].(string)
			}
			return m["debt"].(string)
		}
	}
	t.Fatalf("balance %s not listed", uid)
	return ""
}

func TestEndToEnd(t *testing.T) {
	base, writeTok, readTok := liveAPI(t)
	wallet, card, food := setupRecords(t, base, writeTok)
	s := &Server{Tools: Tools(&Client{BaseURL: base, Token: writeTok}, false)}

	// create
	tx := mustCall(t, s, "create_transaction", map[string]any{
		"type": "expense", "amount": 120.5, "currency": "THB", "balance_uid": wallet,
		"category_uid": food, "spent_at": "2026-10-06T12:30:00+08:00", "note": "Lunch",
	})
	uid := tx["uid"].(string)
	if tx["amount"] != "120.50" || tx["account"] != "Wallet" {
		t.Fatalf("created: %v", tx)
	}
	if got := balanceOf(t, s, wallet); got != "879.50" {
		t.Fatalf("wallet after create: %s", got)
	}

	// list + get
	list := mustCall(t, s, "list_transactions", map[string]any{"category_uid": food, "from": "2026-10-01T00:00:00+08:00"})
	if list["count"].(float64) != 1 {
		t.Fatalf("list: %v", list)
	}
	if got := mustCall(t, s, "get_transaction", map[string]any{"uid": strings.ToUpper(uid)}); got["note"] != "Lunch" {
		t.Fatalf("get: %v", got)
	}

	// partial update: amount only; note and category are kept
	upd := mustCall(t, s, "update_transaction", map[string]any{"uid": uid, "amount": "150"})
	if upd["amount"] != "150.00" || upd["note"] != "Lunch" || upd["category_uid"] != food || upd["version"].(float64) != 2 {
		t.Fatalf("update: %v", upd)
	}
	if got := balanceOf(t, s, wallet); got != "850.00" {
		t.Fatalf("wallet after update: %s", got)
	}

	// stale version: nothing written
	if text, isErr := callTool(t, s, "update_transaction", map[string]any{"uid": uid, "version": 1, "note": "x"}); !isErr || !strings.Contains(text, "version_conflict") {
		t.Fatalf("stale update: %v %s", isErr, text)
	}

	// expense -> transfer to the card (category dropped automatically), clear the note
	upd = mustCall(t, s, "update_transaction", map[string]any{"uid": uid, "version": 2, "type": "transfer", "to_balance_uid": card, "note": ""})
	if upd["type"] != "transfer" || upd["category_uid"] != nil || upd["to_account"] != "Card" || upd["note"] != "" {
		t.Fatalf("to transfer: %v", upd)
	}

	// validation errors come back readable
	if text, isErr := callTool(t, s, "update_transaction", map[string]any{"uid": uid, "type": "expense"}); !isErr || !strings.Contains(text, "category_uid") {
		t.Fatalf("missing category: %v %s", isErr, text)
	}

	// read-only token cannot write
	ro := &Server{Tools: Tools(&Client{BaseURL: base, Token: readTok}, false)}
	if text, isErr := callTool(t, ro, "delete_transaction", map[string]any{"uid": uid}); !isErr || !strings.Contains(text, "insufficient_scope") {
		t.Fatalf("read token delete: %v %s", isErr, text)
	}

	// delete with a stale version fails, with the current one succeeds
	if _, isErr := callTool(t, s, "delete_transaction", map[string]any{"uid": uid, "version": 1}); !isErr {
		t.Fatal("stale delete succeeded")
	}
	mustCall(t, s, "delete_transaction", map[string]any{"uid": uid, "version": 3})
	if got := balanceOf(t, s, wallet); got != "1000.00" {
		t.Fatalf("wallet after delete: %s", got)
	}
	if text, isErr := callTool(t, s, "get_transaction", map[string]any{"uid": uid}); !isErr || !strings.Contains(text, "HTTP 404") {
		t.Fatalf("get deleted: %s", text)
	}

	// bad token
	bad := &Server{Tools: Tools(&Client{BaseURL: base, Token: "ext_nope"}, false)}
	if text, isErr := callTool(t, bad, "list_transactions", map[string]any{}); !isErr || !strings.Contains(text, "HTTP 401") {
		t.Fatalf("bad token: %s", text)
	}
}

// TestEndToEndPlanned: plan a transaction, list it, edit it without status
// or auto_post, confirm it and see the balance change.
func TestEndToEndPlanned(t *testing.T) {
	base, writeTok, readTok := liveAPI(t)
	wallet, _, food := setupRecords(t, base, writeTok)
	s := &Server{Tools: Tools(&Client{BaseURL: base, Token: writeTok}, false)}

	tx := mustCall(t, s, "create_transaction", map[string]any{
		"type": "expense", "amount": "300", "currency": "THB", "balance_uid": wallet, "category_uid": food,
		"spent_at": "2099-02-01T09:00:00+07:00", "status": "planned", "auto_post": false,
	})
	uid := tx["uid"].(string)
	if tx["status"] != "planned" || tx["auto_post"] != false || balanceOf(t, s, wallet) != "1000.00" {
		t.Fatalf("created: %v", tx)
	}
	if list := mustCall(t, s, "list_transactions", map[string]any{"balance_uid": wallet, "type": "expense"}); list["count"].(float64) != 0 {
		t.Fatalf("default list shows planned: %v", list)
	}
	list := mustCall(t, s, "list_transactions", map[string]any{"status": "planned"})
	if rows := list["transactions"].([]any); len(rows) != 1 || rows[0].(map[string]any)["status"] != "planned" {
		t.Fatalf("planned list: %v", list)
	}

	// Neither field sent: both are kept (auto_post false, not the default).
	upd := mustCall(t, s, "update_transaction", map[string]any{"uid": uid, "amount": "320", "note": "Rent"})
	if upd["status"] != "planned" || upd["auto_post"] != false || upd["amount"] != "320.00" || balanceOf(t, s, wallet) != "1000.00" {
		t.Fatalf("update: %v", upd)
	}
	for _, auto := range []bool{true, false} {
		upd = mustCall(t, s, "update_transaction", map[string]any{"uid": uid, "auto_post": auto})
		if upd["status"] != "planned" || upd["auto_post"] != auto {
			t.Fatalf("auto_post %v: %v", auto, upd)
		}
	}

	// read-only mode does not offer the tool; a read token cannot use it
	ro := &Server{Tools: Tools(&Client{BaseURL: base, Token: writeTok}, true)}
	resps := rpc(t, ro, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"confirm_transaction","arguments":{"uid":"`+uid+`"}}}`)
	if resps[0]["error"] == nil {
		t.Fatalf("confirm offered in read-only mode: %v", resps[0])
	}
	reader := &Server{Tools: Tools(&Client{BaseURL: base, Token: readTok}, false)}
	if text, isErr := callTool(t, reader, "confirm_transaction", map[string]any{"uid": uid}); !isErr || !strings.Contains(text, "insufficient_scope") {
		t.Fatalf("read token confirm: %v %s", isErr, text)
	}
	if text, isErr := callTool(t, s, "confirm_transaction", map[string]any{"uid": uid, "version": 1}); !isErr || !strings.Contains(text, "version_conflict") {
		t.Fatalf("stale confirm: %v %s", isErr, text)
	}
	if got := balanceOf(t, s, wallet); got != "1000.00" {
		t.Fatalf("wallet before confirm: %s", got)
	}

	done := mustCall(t, s, "confirm_transaction", map[string]any{"uid": uid, "version": upd["version"], "spent_at": "2026-10-06T12:00:00+07:00"})
	if done["status"] != "posted" || done["auto_post"] != false || done["spent_at"] != "2026-10-06T12:00:00+07:00" || balanceOf(t, s, wallet) != "680.00" {
		t.Fatalf("confirmed: %v", done)
	}
	// Repeating, even with the old version, changes nothing.
	again := mustCall(t, s, "confirm_transaction", map[string]any{"uid": uid, "version": 1})
	if again["version"] != done["version"] || balanceOf(t, s, wallet) != "680.00" {
		t.Fatalf("repeat: %v", again)
	}
}

// TestEndToEndPlannedTransfer: editing a planned cross-currency transfer
// leaves its estimated to_amount an estimate, and posting a manual one keeps
// the amount.
func TestEndToEndPlannedTransfer(t *testing.T) {
	rates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"amount":1.0,"base":"USD","date":"2026-10-12","rates":{"THB":33}}`))
	}))
	t.Cleanup(rates.Close)
	base, writeTok, _ := liveAPI(t, func(s *api.Server) { s.FX = &fx.Client{BaseURL: rates.URL} })
	wallet, _, _ := setupRecords(t, base, writeTok)
	usd := postRecord(t, base, writeTok, "/api/balances", `{"name":"USD","type":"payment_account","currency":"USD","balance":"500"}`)
	s := &Server{Tools: Tools(&Client{BaseURL: base, Token: writeTok}, false)}
	plan := map[string]any{
		"type": "transfer", "amount": "10", "currency": "USD", "balance_uid": usd, "to_balance_uid": wallet,
		"spent_at": "2099-02-01T09:00:00+07:00", "status": "planned",
	}

	tx := mustCall(t, s, "create_transaction", plan)
	if tx["to_amount"] != "330.00" || tx["rate_source"] != "frankfurter" || tx["auto_post"] != true {
		t.Fatalf("created: %v", tx)
	}
	for _, change := range []map[string]any{{"note": "x"}, {"amount": "20"}, {"spent_at": "2099-03-01T09:00:00+07:00"}} {
		change["uid"] = tx["uid"]
		upd := mustCall(t, s, "update_transaction", change)
		if upd["rate_source"] != "frankfurter" || upd["status"] != "planned" || upd["auto_post"] != true {
			t.Fatalf("update %v: %v", change, upd)
		}
	}

	plan["to_amount"] = "340"
	tx = mustCall(t, s, "create_transaction", plan)
	upd := mustCall(t, s, "update_transaction", map[string]any{"uid": tx["uid"], "status": "posted", "spent_at": "2026-10-06T12:00:00+07:00"})
	if upd["status"] != "posted" || upd["to_amount"] != "340.00" || upd["rate_source"] != "manual" || balanceOf(t, s, wallet) != "1340.00" {
		t.Fatalf("posted manual: %v", upd)
	}
}

// TestEndToEndAssetSale: the sale fields (incl. the boolean
// entire_asset_sale) go through create and update, and the merge keeps them.
func TestEndToEndAssetSale(t *testing.T) {
	base, writeTok, _ := liveAPI(t)
	wallet, _, _ := setupRecords(t, base, writeTok)
	gold := postRecord(t, base, writeTok, "/api/balances", `{"name":"Gold","type":"other_asset","currency":"THB","balance":"500"}`)
	loss := postRecord(t, base, writeTok, "/api/categories", `{"name":"Investment loss","type":"expense"}`)
	s := &Server{Tools: Tools(&Client{BaseURL: base, Token: writeTok}, false)}

	tx := mustCall(t, s, "create_transaction", map[string]any{
		"type": "asset_sale", "amount": "200", "currency": "THB", "balance_uid": wallet, "to_balance_uid": gold,
		"gain_loss": "-20", "category_uid": loss, "spent_at": "2026-10-06T12:30:00+08:00",
	})
	if tx["gain_loss"] != "-20.00" || tx["entire_asset_sale"] != false || balanceOf(t, s, wallet) != "1180.00" {
		t.Fatalf("created: %v", tx)
	}
	// A note-only change keeps the loss and its category; then sell it all.
	upd := mustCall(t, s, "update_transaction", map[string]any{"uid": tx["uid"], "note": "sold", "amount": "500", "entire_asset_sale": true})
	if upd["gain_loss"] != "-20.00" || upd["category_uid"] != loss || upd["entire_asset_sale"] != true || upd["note"] != "sold" {
		t.Fatalf("update: %v", upd)
	}
	all := mustCall(t, s, "list_balances", map[string]any{"include_hidden": true})
	for _, b := range all["balances"].([]any) {
		if m := b.(map[string]any); m["uid"] == gold && (m["hidden"] != true || m["balance"] != "0.00") {
			t.Errorf("gold after entire sale: %v", m)
		}
	}
}

// TestEndToEndCloseAccount: close_account goes through create as a
// boolean and hides the repaid loan.
func TestEndToEndCloseAccount(t *testing.T) {
	base, writeTok, _ := liveAPI(t)
	wallet, _, _ := setupRecords(t, base, writeTok)
	loan := postRecord(t, base, writeTok, "/api/balances", `{"name":"Loan","type":"other_liability","currency":"THB","debt":"300","limit":"300"}`)
	s := &Server{Tools: Tools(&Client{BaseURL: base, Token: writeTok}, false)}

	tx := mustCall(t, s, "create_transaction", map[string]any{
		"type": "repay_debt", "amount": "300", "currency": "THB", "balance_uid": wallet, "to_balance_uid": loan,
		"close_account": true, "spent_at": "2026-10-06T12:30:00+08:00",
	})
	if tx["close_account"] != true {
		t.Fatalf("created: %v", tx)
	}
	// A note-only change keeps the flag.
	if upd := mustCall(t, s, "update_transaction", map[string]any{"uid": tx["uid"], "note": "paid off"}); upd["close_account"] != true {
		t.Fatalf("update: %v", upd)
	}
	all := mustCall(t, s, "list_balances", map[string]any{"include_hidden": true})
	for _, b := range all["balances"].([]any) {
		if m := b.(map[string]any); m["uid"] == loan && (m["hidden"] != true || m["debt"] != "0.00") {
			t.Errorf("loan after closing repayment: %v", m)
		}
	}
}

// TestEndToEndSplits: a split expense goes through create (amount from the
// splits), a note-only update keeps the splits, new splits replace them (the
// amount follows) and an empty list with a category makes it plain again.
func TestEndToEndSplits(t *testing.T) {
	base, writeTok, _ := liveAPI(t)
	wallet, _, food := setupRecords(t, base, writeTok)
	home := postRecord(t, base, writeTok, "/api/categories", `{"name":"Household","type":"expense"}`)
	s := &Server{Tools: Tools(&Client{BaseURL: base, Token: writeTok}, false)}

	tx := mustCall(t, s, "create_transaction", map[string]any{
		"type": "expense", "currency": "THB", "balance_uid": wallet, "spent_at": "2026-10-06T12:30:00+08:00",
		"splits": []any{map[string]any{"amount": "80", "category_uid": food, "note": "veg"}, map[string]any{"amount": 20, "category_uid": home}},
	})
	if tx["amount"] != "100.00" || tx["category_uid"] != nil || len(tx["splits"].([]any)) != 2 || balanceOf(t, s, wallet) != "900.00" {
		t.Fatalf("created: %v", tx)
	}
	upd := mustCall(t, s, "update_transaction", map[string]any{"uid": tx["uid"], "note": "receipt"})
	if upd["note"] != "receipt" || upd["amount"] != "100.00" || len(upd["splits"].([]any)) != 2 {
		t.Fatalf("note update: %v", upd)
	}
	upd = mustCall(t, s, "update_transaction", map[string]any{"uid": tx["uid"], "splits": []any{
		map[string]any{"amount": "50", "category_uid": food}, map[string]any{"amount": "10", "category_uid": home}, map[string]any{"amount": "5", "category_uid": home},
	}})
	if upd["amount"] != "65.00" || len(upd["splits"].([]any)) != 3 || balanceOf(t, s, wallet) != "935.00" {
		t.Fatalf("splits update: %v", upd)
	}
	upd = mustCall(t, s, "update_transaction", map[string]any{"uid": tx["uid"], "splits": []any{}, "category_uid": food})
	if upd["amount"] != "65.00" || upd["splits"] != nil || upd["category_uid"] != food {
		t.Fatalf("plain again: %v", upd)
	}
}

// TestEndToEndBalances: create a balance, edit it partially (a manual
// amount records a balance adjustment), hide it and show it again.
func TestEndToEndBalances(t *testing.T) {
	base, writeTok, readTok := liveAPI(t)
	s := &Server{Tools: Tools(&Client{BaseURL: base, Token: writeTok}, false)}

	card := mustCall(t, s, "create_balance", map[string]any{"name": "Visa", "type": "credit_card", "currency": "THB", "debt": "0", "limit": 30000})
	uid := card["uid"].(string)
	if card["limit"] != "30000.00" || card["version"].(float64) != 1 {
		t.Fatalf("created: %v", card)
	}
	if text, isErr := callTool(t, s, "create_balance", map[string]any{"name": "Cash", "type": "payment_account", "currency": "THB"}); !isErr || !strings.Contains(text, "balance") {
		t.Fatalf("missing balance: %v %s", isErr, text)
	}

	// limit and description only: no adjustment
	upd := mustCall(t, s, "update_balance", map[string]any{"uid": uid, "limit": "40000", "description": "main card"})
	if upd["limit"] != "40000.00" || upd["debt"] != "0.00" || upd["name"] != "Visa" || upd["description"] != "main card" || upd["version"].(float64) != 2 {
		t.Fatalf("update limit: %v", upd)
	}
	// debt override with the current version: a balance_adjustment is recorded
	upd = mustCall(t, s, "update_balance", map[string]any{"uid": uid, "version": 2, "debt": "1200.50"})
	if upd["debt"] != "1200.50" || upd["limit"] != "40000.00" || upd["description"] != "main card" {
		t.Fatalf("update debt: %v", upd)
	}
	adj := mustCall(t, s, "list_transactions", map[string]any{"type": "balance_adjustment", "balance_uid": uid})
	if adj["count"].(float64) != 1 {
		t.Fatalf("adjustments: %v", adj)
	}
	// stale version
	if text, isErr := callTool(t, s, "update_balance", map[string]any{"uid": uid, "version": 2, "name": "x"}); !isErr || !strings.Contains(text, "version_conflict") {
		t.Fatalf("stale: %v %s", isErr, text)
	}

	// hide with a rename, then show again
	upd = mustCall(t, s, "update_balance", map[string]any{"uid": uid, "name": "Old Visa", "hidden": true})
	if upd["hidden"] != true || upd["name"] != "Old Visa" {
		t.Fatalf("hide: %v", upd)
	}
	if list := mustCall(t, s, "list_balances", map[string]any{}); list["count"].(float64) != 0 {
		t.Fatalf("hidden still listed: %v", list)
	}
	if got := mustCall(t, s, "get_balance", map[string]any{"uid": uid}); got["hidden"] != true {
		t.Fatalf("get: %v", got)
	}
	if upd = mustCall(t, s, "update_balance", map[string]any{"uid": uid, "hidden": false}); upd["hidden"] != false {
		t.Fatalf("unhide: %v", upd)
	}

	// read-only token cannot write
	ro := &Server{Tools: Tools(&Client{BaseURL: base, Token: readTok}, false)}
	if text, isErr := callTool(t, ro, "create_balance", map[string]any{"name": "X", "type": "payment_account", "currency": "THB", "balance": "1"}); !isErr || !strings.Contains(text, "insufficient_scope") {
		t.Fatalf("read token create: %v %s", isErr, text)
	}
}
