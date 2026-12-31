package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/timerange"
)

// Tool is one MCP tool.
type Tool struct {
	Name        string
	Title       string
	Description string
	InputSchema map[string]any
	// ReadOnly tools only read; the others change data (Destructive: delete).
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	Handler     func(ctx context.Context, args json.RawMessage) (any, error)
}

func (t Tool) descriptor() map[string]any {
	return map[string]any{
		"name":        t.Name,
		"title":       t.Title,
		"description": t.Description,
		"inputSchema": t.InputSchema,
		"annotations": map[string]any{
			"title":           t.Title,
			"readOnlyHint":    t.ReadOnly,
			"destructiveHint": t.Destructive,
			"idempotentHint":  t.Idempotent,
			"openWorldHint":   false,
		},
	}
}

// Tools returns the tools backed by c. With readOnly, only the tools that
// never write are returned.
func Tools(c *Client, readOnly bool) []Tool {
	all := []Tool{
		listBalancesTool(c),
		getBalanceTool(c),
		createBalanceTool(c),
		updateBalanceTool(c),
		listCategoriesTool(c),
		getBudgetsTool(c),
		getInvestmentSummaryTool(c),
		listTransactionsTool(c),
		getTransactionTool(c),
		createTransactionTool(c),
		updateTransactionTool(c),
		confirmTransactionTool(c),
		deleteTransactionTool(c),
	}
	if !readOnly {
		return all
	}
	var ro []Tool
	for _, t := range all {
		if t.ReadOnly {
			ro = append(ro, t)
		}
	}
	return ro
}

// ---- argument helpers -------------------------------------------------------

// decodeArgs decodes tool arguments strictly: an unknown argument is an
// error, so a misspelt field (e.g. "category" for "category_uid") is
// reported instead of silently ignored.
func decodeArgs(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	return nil
}

// decimal accepts a JSON string or number and keeps its exact text, so
// "120.50" and 120.50 both reach the API as "120.50"-ish text (the API
// parses it exactly; no float rounding happens here).
type decimal string

func (d *decimal) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*d = decimal(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return errors.New("must be a decimal string such as \"120.50\"")
	}
	*d = decimal(n.String())
	return nil
}

// pathUID checks a uid before it is put into a URL path.
func pathUID(name, uid string) (string, error) {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	u, err := common_type.ParseUID(uid)
	if err != nil {
		return "", fmt.Errorf("%s %w: use a uid from a list or get tool, got %q", name, err, uid)
	}
	return u.String(), nil
}

// versionETag is the If-Match value for an optional version argument.
func versionETag(v *int64) (string, error) {
	if v == nil {
		return "", nil
	}
	if *v < 1 {
		return "", errors.New("version must be a positive integer")
	}
	return common_type.FormatETag(*v), nil
}

func setIf(q url.Values, key, val string) {
	if v := strings.TrimSpace(val); v != "" {
		q.Set(key, v)
	}
}

// schema helpers
func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func enum(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": vals}
}

// decimalSchema is a decimal amount, preferably a string.
func decimalSchema(desc string) map[string]any {
	return map[string]any{"type": []string{"string", "number"}, "description": desc}
}

var writableTypes = []string{"expense", "income", "transfer", "asset_purchase", "return_on_investment", "asset_sale", "repay_debt"}

const (
	descAmount     = `Amount as a decimal string, > 0, with at most the currency's minor digits, e.g. "120.50" (THB), "1500" (JPY). Never negative: the type gives the direction. For asset_sale (the principal) it may be "0" when the asset's principal was already recovered; gain_loss must then be a gain and the whole proceeds are profit.`
	descCurrency   = "ISO 4217 code, e.g. THB. Must equal the currency of the source balance (balance_uid)."
	descBalance    = "uid of the source balance: the paying balance (expense, asset_purchase), receiving balance (income, return_on_investment; asset_sale: where the sale proceeds arrive) or the balance money leaves (transfer; repay_debt: a payment_account). From list_balances."
	descToBalance  = "uid of the destination balance. Required for transfer (any other balance), asset_purchase (an other_asset) return_on_investment (the other_asset the return came from; its value is not changed), asset_sale (the other_asset sold; it goes down by amount) and repay_debt (the credit_card or other_liability being paid down). Not allowed otherwise."
	descCategory   = "uid of the category, from list_categories. Required for every type except transfer (not allowed), repay_debt and asset_sale: an expense category for expense and asset_purchase, an income category for income and return_on_investment. For repay_debt it is optional and only allowed with interest_amount or fee_amount: the expense category of those charges. For asset_sale it is optional and only allowed with a gain_loss: an income category for a gain, an expense category for a loss."
	descSpentAt    = "When it happened, or for a planned one when it is due: RFC 3339 with a UTC offset, e.g. 2026-10-06T12:30:00+08:00. Use the user's offset; ask if unknown."
	descNote       = "Optional free text, at most 1000 characters."
	descSplits     = "Optional, expense and income only: split one transaction (e.g. a receipt) into 2 to 50 parts, each with its own amount and category. Then omit amount (it is the sum of the splits; if sent it must equal it) and omit category_uid. Only when the user gives the parts."
	descToAmount   = "Transfer only: the amount received by the destination, in its currency. Same currency: omit (or equal amount). Cross-currency: the amount the user says was received (manual rate); omit to convert at the ECB rate of the spent_at date. Never invent it."
	descToCurrency = "Transfer only, optional: must equal the destination balance's currency."
	descForeignAmt = "Optional, expense / income / asset_purchase / return_on_investment only: the amount in another currency, for reference (e.g. 25.00 when a USD purchase was charged as THB to the account). Never affects balances; amount stays the amount in the balance currency. Send with foreign_currency. Only when the user gives it."
	descForeignCur = "ISO 4217 code of foreign_amount, e.g. USD. Required with foreign_amount; must differ from currency."
	descInterest   = "Optional, repay_debt only: interest paid together with the repayment, in currency. amount is then the principal only (what the debt goes down by); the payment account pays amount + interest_amount + fee_amount. Counted as an expense in reports. Only when the user separates it."
	descFee        = "Optional, repay_debt only: other fees paid together with the repayment (late fee, service charge), in currency. Paid from the account like interest_amount; the debt is not reduced by it."
	descGainLoss   = `Optional, asset_sale only: the gain (positive, e.g. "50") or loss (negative, e.g. "-20") of the sale, in currency. amount is then the principal (what the asset goes down by); the receiving account gets amount + gain_loss, so a loss may not exceed amount, and with an amount of 0 a gain is required. Counted as income (gain) or expense (loss) in reports. Only when the user gives it.`
	descEntireSale = "Optional, asset_sale only: true when the user sold the whole asset. Saving the transaction then hides the asset balance (it stays in the ledger and can be shown again)."
	descCloseAcct  = "Optional, repay_debt only: true when this is the last repayment and the user is closing the card or loan. Saving the transaction then hides the repaid balance (it stays in the ledger and can be shown again)."
	descImportRef  = "Optional idempotency key (at most 200 characters, unique per balance), e.g. a bank statement line id. Usually omit."
	descStatus     = "posted: it has happened and moves the balances. planned: it has not happened yet; no balance moves until it is posted. Use planned for something that has not happened."
	descAutoPost   = "Planned only: true = the server posts it on its spent_at date, false = it waits for confirm_transaction."
	descType       = "Transaction type. expense (spending), income (money in), transfer (between the user's own balances, incl. paying a credit card), asset_purchase (buying a tracked asset), return_on_investment (dividend/interest from a tracked asset), asset_sale (selling all or part of a tracked asset, with an optional gain or loss), repay_debt (paying down a credit card or loan from a payment account)."
)

// ---- list_balances ----------------------------------------------------------

func listBalancesTool(c *Client) Tool {
	return Tool{
		Name:  "list_balances",
		Title: "List balances",
		Description: "List the user's balances (bank accounts, wallets, credit cards, assets, loans) with uid, name, type, currency and current amount, plus per-currency totals. " +
			"Use it to turn an account name into the balance_uid a transaction needs. Names can repeat: if a name matches more than one balance, ask the user which. " +
			"Balances the user hid (closed accounts, paid-off loans) are left out unless include_hidden is true.",
		InputSchema: obj(map[string]any{
			"type":           enum("Only balances of this type.", "payment_account", "credit_card", "other_asset", "other_liability"),
			"payable":        map[string]any{"type": "boolean", "description": "Only balances that can pay for an expense (payment_account and credit_card). Cannot be combined with type."},
			"include_hidden": map[string]any{"type": "boolean", "description": "Also list hidden balances (each has hidden: true). Use it when the user names an account that is not in the normal list."},
		}),
		ReadOnly:   true,
		Idempotent: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				Type          string `json:"type"`
				Payable       bool   `json:"payable"`
				IncludeHidden bool   `json:"include_hidden"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			q := url.Values{}
			setIf(q, "type", a.Type)
			if a.Payable {
				q.Set("payable", "true")
			}
			if a.IncludeHidden {
				q.Set("include_hidden", "true")
			}
			v, _, err := c.getJSON(ctx, "/api/balances", q)
			return v, err
		},
	}
}

// ---- list_categories --------------------------------------------------------

func listCategoriesTool(c *Client) Tool {
	return Tool{
		Name:        "list_categories",
		Title:       "List categories",
		Description: "List the user's categories (uid, name, type expense|income, description, and the monthly budget / budget_currency of an expense category that has one). Use it to turn a category name into a category_uid. Do not create categories; if none fits, ask the user.",
		InputSchema: obj(map[string]any{
			"type": enum("Only categories of this type.", "expense", "income"),
		}),
		ReadOnly:   true,
		Idempotent: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				Type string `json:"type"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			q := url.Values{}
			setIf(q, "type", a.Type)
			v, _, err := c.getJSON(ctx, "/api/categories", q)
			return v, err
		},
	}
}

// ---- get_budgets ------------------------------------------------------------

func getBudgetsTool(c *Client) Tool {
	return Tool{
		Name:  "get_budgets",
		Title: "Get budgets",
		Description: "Compare spending with the monthly budgets of the user's expense categories: for each category with a budget, " +
			"budget, spent, remaining (negative = over budget), percent and over_budget for one calendar month, in the budget's currency " +
			"(expenses in other currencies converted at ECB rates). planned is what the user's planned expenses of that month add up to; " +
			"spent and the other fields don't include it, so spent + planned is the expected total. Budgets are set by the user on the web page, not here.",
		InputSchema: obj(map[string]any{
			"month": str("The month, YYYY-MM, e.g. 2026-11. Default: the current month."),
			"tz":    str("Time zone of the month: an IANA name (Asia/Bangkok) or a UTC offset (+07:00). Usually omit it: the time zone of the user's device is used."),
		}),
		ReadOnly:   true,
		Idempotent: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				Month string `json:"month"`
				TZ    string `json:"tz"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			if a.TZ == "" {
				// The month is the user's: this process runs on their device.
				a.TZ = time.Now().Format("-07:00")
			}
			q := url.Values{"tz": {a.TZ}}
			setIf(q, "month", a.Month)
			v, _, err := c.getJSON(ctx, "/api/reports/budgets", q)
			return v, err
		},
	}
}

// ---- get_investment_summary -------------------------------------------------

func getInvestmentSummaryTool(c *Client) Tool {
	return Tool{
		Name:  "get_investment_summary",
		Title: "Get investment summary",
		Description: "How the user's investments and other tracked assets (balances of type other_asset) are doing: the overall gain or loss of each over its whole life, " +
			"per currency and combined into one currency. Use it for questions like \"how is my fund doing\" or \"what have I made or lost on my investments\". " +
			"total_return = income (returns on investment: dividends, interest) + sale_result (gains less losses of sales) + value_change (balance adjustments, " +
			"so manual balance edits count as value changes, corrections included). return_percent is total_return as a percentage of invested (the money put in); " +
			"it ignores how long the money was invested, so don't present it as a yearly rate. " +
			"other_asset can also be things like a laptop or a car: name the assets wanted in balance_uid to keep those out of the totals. " +
			"Hidden assets, sold ones included, are left out unless asked for (include_hidden, or name them in balance_uid); hidden_count says how many were. " +
			"A null figure is unknown, not zero: income, total_return and return_percent are null when an exchange rate for a return paid in another currency is missing " +
			"(the asset's error says why); return_percent is also null when invested is 0 or less; " +
			"combined and converted are null when a rate to their currency is missing (conversion.error says why), and combined when any asset's income is unknown " +
			"or there are no assets.",
		InputSchema: obj(map[string]any{
			"balance_uid":    str("Only these assets: one or more other_asset uids from list_balances, separated by commas. Default: every visible other_asset."),
			"include_hidden": map[string]any{"type": "boolean", "description": "Also include hidden and sold assets when balance_uid is omitted. Default false."},
			"currency":       str("ISO 4217 code for the combined and converted figures, e.g. USD. Default: the user's base currency."),
		}),
		ReadOnly:   true,
		Idempotent: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				BalanceUID    string `json:"balance_uid"`
				IncludeHidden bool   `json:"include_hidden"`
				Currency      string `json:"currency"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			// Today, for exchange rates, is the user's: this process runs on their device.
			q := url.Values{"tz": {time.Now().Format("-07:00")}}
			setIf(q, "balance_uid", a.BalanceUID)
			if a.IncludeHidden {
				q.Set("include_hidden", "true")
			}
			setIf(q, "currency", a.Currency)
			v, _, err := c.getJSON(ctx, "/api/reports/investment-summary", q)
			return v, err
		},
	}
}

// ---- list_transactions ------------------------------------------------------

const (
	defaultListLimit = 50
	maxListLimit     = 500
)

func listTransactionsTool(c *Client) Tool {
	return Tool{
		Name:  "list_transactions",
		Title: "List transactions",
		Description: "List the user's transactions, newest first by spent_at, with optional filters. Lists posted ones only, unless status says otherwise. " +
			"Each row has uid, type, status, auto_post, amount, currency, balance_uid/account (name), to_balance_uid/to_account, category_uid, spent_at, note and version. " +
			"Category names are not included: map category_uid with list_categories. " +
			"Paged: while next_cursor is not null, call again with cursor=next_cursor and the same filters to get more.",
		InputSchema: obj(map[string]any{
			"from":         str("Only transactions on or after this date (YYYY-MM-DD, from the start of that day), e.g. 2026-10-01. An RFC 3339 date-time with offset (2026-10-01T09:00:00+08:00) is also accepted for an exact time."),
			"to":           str("Only transactions on or before this date (YYYY-MM-DD, through the end of that day), e.g. 2026-10-31. An RFC 3339 date-time with offset is also accepted for an exact time."),
			"tz":           str("Time zone of date-only from/to: an IANA name (Asia/Bangkok) or a UTC offset (+07:00). Usually omit it: dates are then read in the time zone of the user's device."),
			"status":       enum("posted (default), planned (not happened yet) or all.", "posted", "planned", "all"),
			"type":         enum("Only this type.", append(append([]string{}, writableTypes...), "balance_adjustment", "beginning_balance")...),
			"category_uid": str("Only transactions in this category (uid from list_categories)."),
			"balance_uid":  str("Only transactions from or to this balance (uid from list_balances)."),
			"q":            str("Search words (case-insensitive, at most 10 words, 200 characters). Every word must appear in the note, a balance name, the category name, the import_ref, the type or a currency code; a word that is a number (e.g. 120.50) also matches the amount, to_amount or foreign_amount exactly."),
			"limit":        map[string]any{"type": "integer", "minimum": 1, "maximum": maxListLimit, "description": fmt.Sprintf("Page size, default %d, at most %d.", defaultListLimit, maxListLimit)},
			"cursor":       str("next_cursor from the previous page (keep the other filters the same)."),
		}),
		ReadOnly:   true,
		Idempotent: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				From        string `json:"from"`
				To          string `json:"to"`
				TZ          string `json:"tz"`
				Status      string `json:"status"`
				Type        string `json:"type"`
				CategoryUID string `json:"category_uid"`
				BalanceUID  string `json:"balance_uid"`
				Q           string `json:"q"`
				Limit       *int   `json:"limit"`
				Cursor      string `json:"cursor"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			limit := defaultListLimit
			if a.Limit != nil {
				if *a.Limit < 1 || *a.Limit > maxListLimit {
					return nil, fmt.Errorf("limit must be between 1 and %d", maxListLimit)
				}
				limit = *a.Limit
			}
			q := url.Values{"limit": {strconv.Itoa(limit)}}
			if a.TZ == "" {
				// Dates are days on the user's device: this process runs there.
				a.From, a.To = localDayStart(a.From), localDayEnd(a.To)
			}
			setIf(q, "from", a.From)
			setIf(q, "to", a.To)
			setIf(q, "tz", a.TZ)
			setIf(q, "status", a.Status)
			setIf(q, "type", a.Type)
			setIf(q, "category_uid", a.CategoryUID)
			setIf(q, "balance_uid", a.BalanceUID)
			setIf(q, "q", a.Q)
			setIf(q, "cursor", a.Cursor)
			v, _, err := c.getJSON(ctx, "/api/transactions", q)
			return v, err
		},
	}
}

// ---- get_transaction --------------------------------------------------------

func getTransactionTool(c *Client) Tool {
	return Tool{
		Name:        "get_transaction",
		Title:       "Get a transaction",
		Description: "Get one transaction by uid, with its current version.",
		InputSchema: obj(map[string]any{"uid": str("The transaction uid.")}, "uid"),
		ReadOnly:    true,
		Idempotent:  true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				UID string `json:"uid"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			uid, err := pathUID("uid", a.UID)
			if err != nil {
				return nil, err
			}
			v, _, err := c.getJSON(ctx, "/api/transactions/"+uid, nil)
			return v, err
		},
	}
}

// ---- create_transaction -----------------------------------------------------

// txFields are the writable transaction fields, as the API names them. nil
// means "not given".
type txFields struct {
	Type         *string  `json:"type"`
	Amount       *decimal `json:"amount"`
	Currency     *string  `json:"currency"`
	BalanceUID   *string  `json:"balance_uid"`
	ToBalanceUID *string  `json:"to_balance_uid"`
	CategoryUID  *string  `json:"category_uid"`
	SpentAt      *string  `json:"spent_at"`
	Note         *string  `json:"note"`
	ToAmount     *decimal `json:"to_amount"`
	ToCurrency   *string  `json:"to_currency"`
	ImportRef    *string  `json:"import_ref"`
	// Optional foreign-currency amount (reference only).
	ForeignAmount   *decimal `json:"foreign_amount"`
	ForeignCurrency *string  `json:"foreign_currency"`
	// Optional interest and fees of a debt repayment.
	InterestAmount *decimal `json:"interest_amount"`
	FeeAmount      *decimal `json:"fee_amount"`
	CloseAccount   *bool    `json:"close_account"`
	// Optional result of an asset sale.
	GainLoss        *decimal `json:"gain_loss"`
	EntireAssetSale *bool    `json:"entire_asset_sale"`
	// Optional splits of an expense or income (nil = not given; an empty
	// list on update removes them).
	Splits *[]splitArg `json:"splits"`
	// posted or planned, and how a planned one gets posted.
	Status   *string `json:"status"`
	AutoPost *bool   `json:"auto_post"`
}

// splitArg is one split of a split expense or income.
type splitArg struct {
	Amount      decimal `json:"amount"`
	CategoryUID string  `json:"category_uid"`
	Note        string  `json:"note,omitempty"`
}

// splitsSchema is the JSON schema of the splits argument.
func splitsSchema(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": desc,
		"items": obj(map[string]any{
			"amount":       decimalSchema("Amount of this split, > 0, in the transaction currency."),
			"category_uid": str("uid of this split's category, from list_categories: an expense category on an expense, an income category on income."),
			"note":         str("Optional note for this split, at most 200 characters."),
		}, "amount", "category_uid"),
	}
}

// given returns the fields that were set, keyed by API name.
func (f txFields) given() map[string]string {
	m := map[string]string{}
	putStr(m, "type", f.Type)
	putDec(m, "amount", f.Amount)
	putStr(m, "currency", f.Currency)
	putStr(m, "balance_uid", f.BalanceUID)
	putStr(m, "to_balance_uid", f.ToBalanceUID)
	putStr(m, "category_uid", f.CategoryUID)
	putStr(m, "spent_at", f.SpentAt)
	putStr(m, "note", f.Note)
	putDec(m, "to_amount", f.ToAmount)
	putStr(m, "to_currency", f.ToCurrency)
	putStr(m, "import_ref", f.ImportRef)
	putDec(m, "foreign_amount", f.ForeignAmount)
	putStr(m, "foreign_currency", f.ForeignCurrency)
	putDec(m, "interest_amount", f.InterestAmount)
	putDec(m, "fee_amount", f.FeeAmount)
	putDec(m, "gain_loss", f.GainLoss)
	putBool(m, "entire_asset_sale", f.EntireAssetSale)
	putBool(m, "close_account", f.CloseAccount)
	putStr(m, "status", f.Status)
	putBool(m, "auto_post", f.AutoPost)
	return m
}

func txProperties() map[string]any {
	return map[string]any{
		"type":              enum(descType, writableTypes...),
		"amount":            decimalSchema(descAmount),
		"currency":          str(descCurrency),
		"balance_uid":       str(descBalance),
		"to_balance_uid":    str(descToBalance),
		"category_uid":      str(descCategory),
		"spent_at":          str(descSpentAt),
		"note":              str(descNote),
		"to_amount":         decimalSchema(descToAmount),
		"to_currency":       str(descToCurrency),
		"import_ref":        str(descImportRef),
		"foreign_amount":    decimalSchema(descForeignAmt),
		"foreign_currency":  str(descForeignCur),
		"interest_amount":   decimalSchema(descInterest),
		"fee_amount":        decimalSchema(descFee),
		"gain_loss":         decimalSchema(descGainLoss),
		"entire_asset_sale": map[string]any{"type": "boolean", "description": descEntireSale},
		"close_account":     map[string]any{"type": "boolean", "description": descCloseAcct},
		"splits":            splitsSchema(descSplits),
		"status":            enum(descStatus, "posted", "planned"),
		"auto_post":         map[string]any{"type": "boolean", "description": descAutoPost},
	}
}

// apiBody is the JSON body for a transaction write: the string fields as
// they are, entire_asset_sale and close_account as booleans (omitted unless
// "true"), auto_post as a boolean either way (omitted does not mean false).
func apiBody(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k == "entire_asset_sale" || k == "close_account" {
			if b, _ := strconv.ParseBool(strings.TrimSpace(v)); b {
				out[k] = true
			}
			continue
		}
		if k == "auto_post" {
			out[k], _ = strconv.ParseBool(v)
			continue
		}
		out[k] = v
	}
	return out
}

func createTransactionTool(c *Client) Tool {
	return Tool{
		Name:  "create_transaction",
		Title: "Create a transaction",
		Description: "Record one transaction; the affected balances move at once, unless status is planned (for something that has not happened yet). " +
			"status defaults to posted, even for a future date; auto_post to true. " +
			"Before recording a payment, check list_transactions (status planned, then posted near the date) for it: confirm a planned one instead of adding a duplicate. " +
			"Only use values the user gave: never invent the amount, account, category or date. " +
			"Resolve balance and category names to uids first (list_balances, list_categories). " +
			"amount is required unless splits are given. " +
			"Returns the stored transaction (uid, version, account names; for a cross-currency transfer also to_amount and the exchange rate).",
		InputSchema: obj(txProperties(), "type", "currency", "balance_uid", "spent_at"),
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a txFields
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			body := map[string]string{}
			for k, v := range a.given() {
				if strings.TrimSpace(v) != "" {
					body[k] = v
				}
			}
			out := apiBody(body)
			if a.Splits != nil && len(*a.Splits) > 0 {
				out["splits"] = *a.Splits
			}
			res, err := c.do(ctx, http.MethodPost, "/api/transactions", nil, out, "")
			if err != nil {
				return nil, err
			}
			return decode(res.Body)
		},
	}
}

// ---- update_transaction -----------------------------------------------------

func updateTransactionTool(c *Client) Tool {
	props := txProperties()
	props["uid"] = str("uid of the transaction to change.")
	props["version"] = map[string]any{"type": "integer", "minimum": 1, "description": "Optional: the version you last showed the user. If the transaction has changed since, nothing is written and the current record is returned in the error."}
	props["note"] = str(descNote + ` Send "" to clear it.`)
	props["to_amount"] = decimalSchema(descToAmount + ` On a cross-currency transfer with a manual rate, send it again when changing amount, currency, balances or the date (or "" to switch to the ECB rate).`)
	props["import_ref"] = str(descImportRef + ` Send "" to clear it.`)
	props["foreign_amount"] = decimalSchema(descForeignAmt + ` Send "" (and foreign_currency "") to remove it.`)
	props["interest_amount"] = decimalSchema(descInterest + ` Send "" to remove it.`)
	props["fee_amount"] = decimalSchema(descFee + ` Send "" to remove it.`)
	props["gain_loss"] = decimalSchema(descGainLoss + ` Send "" to remove it.`)
	props["splits"] = splitsSchema(descSplits + " Replaces all current splits; omit amount (and category_uid) to have them follow. Send [] to make a split transaction a plain one (then also send category_uid). Splits are kept when you leave them out, unless you set category_uid or change the type to one other than expense or income.")
	props["adjustment_direction"] = enum("Balance adjustments and beginning balances only: whether the adjustment raised (increase) or lowered (decrease) the balance (for an asset) or the debt (for a credit card or other liability); for a beginning balance, decrease means it started below zero.", "increase", "decrease")
	return Tool{
		Name:  "update_transaction",
		Title: "Update a transaction",
		Description: "Change some fields of a transaction; fields you leave out keep their current values. " +
			"Balances are corrected automatically (the old effect is reversed, the new one applied); a planned transaction moves none. " +
			"When the type changes, send the fields the new type needs (e.g. category_uid when changing a transfer to an expense, to_balance_uid when changing to a transfer); " +
			"to_balance_uid is dropped automatically for types without a destination, category_uid for a transfer (and for a repay_debt left without interest or fees, or an asset_sale left without gain_loss), foreign_amount/foreign_currency, interest_amount/fee_amount/close_account and gain_loss/entire_asset_sale for types that do not allow them. " +
			"A balance_adjustment can be edited too (amount, adjustment_direction, balance_uid — any balance type —, spent_at, note) but stays a balance adjustment; its balance moves by the difference. " +
			"A beginning_balance (the amount a balance started with) can be edited the same way except balance_uid; its amount may be 0 and its spent_at may not be later than the balance's other transactions. Returns the updated transaction.",
		InputSchema: obj(props, "uid"),
		Idempotent:  true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				UID                 string  `json:"uid"`
				Version             *int64  `json:"version"`
				AdjustmentDirection *string `json:"adjustment_direction"`
				txFields
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			uid, err := pathUID("uid", a.UID)
			if err != nil {
				return nil, err
			}
			changes := a.given()
			if a.AdjustmentDirection != nil {
				changes["adjustment_direction"] = *a.AdjustmentDirection
			}
			if len(changes) == 0 && a.Splits == nil {
				return nil, errors.New("nothing to change: pass at least one field to update")
			}
			v, res, err := c.getJSON(ctx, "/api/transactions/"+uid, nil)
			if err != nil {
				return nil, err
			}
			cur, ok := v.(map[string]any)
			if !ok {
				return nil, errNotObject
			}
			curVersion, _ := strconv.ParseInt(fmt.Sprint(cur["version"]), 10, 64)
			if a.Version != nil && *a.Version != curVersion {
				b, _ := json.Marshal(map[string]any{"error": "version conflict: the transaction changed since you read it; nothing was written", "code": "version_conflict", "current": cur})
				return nil, &APIError{Status: http.StatusConflict, Body: b}
			}
			body, err := mergeUpdate(cur, changes)
			if err != nil {
				return nil, err
			}
			ifMatch := res.ETag
			if ifMatch == "" {
				ifMatch = common_type.FormatETag(curVersion)
			}
			put, err := c.do(ctx, http.MethodPut, "/api/transactions/"+uid, nil, mergeSplits(cur, changes, a.Splits, apiBody(body)), ifMatch)
			if err != nil {
				return nil, err
			}
			return decode(put.Body)
		},
	}
}

// mergeSplits adds the splits to the PUT body out (built by mergeUpdate):
// the given ones (none for an empty list), else the current ones while the
// transaction stays an expense or income and category_uid is not set
// explicitly. With splits given, the current amount and category are dropped
// unless set explicitly, so the amount follows the splits.
func mergeSplits(cur map[string]any, changes map[string]string, given *[]splitArg, out map[string]any) map[string]any {
	_, explicitCat := changes["category_uid"]
	if given != nil {
		if len(*given) == 0 {
			return out
		}
		out["splits"] = *given
		if _, ok := changes["amount"]; !ok {
			delete(out, "amount")
		}
		if !explicitCat {
			delete(out, "category_uid")
		}
		return out
	}
	typ := helper.Normalize(fmt.Sprint(out["type"]))
	if sp, ok := cur["splits"].([]any); ok && len(sp) > 0 && !explicitCat && (typ == "expense" || typ == "income") {
		out["splits"] = sp
	}
	return out
}

// editable are the stored fields a PUT body carries over from the current
// record (to_amount, to_currency and import_ref are handled separately;
// adjustment_direction is set only on balance adjustments).
var editable = []string{"type", "amount", "currency", "balance_uid", "to_balance_uid", "category_uid", "spent_at", "note", "foreign_amount", "foreign_currency", "interest_amount", "fee_amount", "close_account", "gain_loss", "entire_asset_sale", "adjustment_direction"}

// mergeUpdate builds the PUT body: the current record's editable fields with
// changes applied, cleaned up for the resulting type.
func mergeUpdate(cur map[string]any, changes map[string]string) (map[string]string, error) {
	curStr := func(k string) string { return fieldStr(cur, k) }
	body := mergeFields(cur, editable, changes)
	typ := helper.Normalize(body["type"])
	if typ != "balance_adjustment" && typ != "beginning_balance" {
		delete(body, "adjustment_direction") // let the API reject an explicit one
		if v, ok := changes["adjustment_direction"]; ok {
			body["adjustment_direction"] = v
		}
	}
	_, explicitTo := changes["to_balance_uid"]
	_, explicitCat := changes["category_uid"]
	if typ != "transfer" && typ != "asset_purchase" && typ != "return_on_investment" && typ != "asset_sale" && typ != "repay_debt" && !explicitTo {
		delete(body, "to_balance_uid")
	}
	if typ != "repay_debt" {
		for _, k := range []string{"interest_amount", "fee_amount", "close_account"} {
			if _, explicit := changes[k]; !explicit {
				delete(body, k)
			}
		}
	}
	if typ != "asset_sale" {
		for _, k := range []string{"gain_loss", "entire_asset_sale"} {
			if _, explicit := changes[k]; !explicit {
				delete(body, k)
			}
		}
	}
	for _, k := range []string{"interest_amount", "fee_amount", "gain_loss"} {
		if strings.TrimSpace(body[k]) == "" {
			delete(body, k)
		}
	}
	for _, k := range []string{"entire_asset_sale", "close_account"} {
		if v, ok := body[k]; ok && strings.TrimSpace(v) == "false" {
			delete(body, k) // omitted means false
		}
	}
	// A repay_debt may keep its category only while it has interest or fees.
	_, hasCharges := body["interest_amount"]
	if _, ok := body["fee_amount"]; ok {
		hasCharges = true
	}
	_, hasGainLoss := body["gain_loss"]
	if (typ == "transfer" || (typ == "repay_debt" && !hasCharges) || (typ == "asset_sale" && !hasGainLoss)) && !explicitCat {
		delete(body, "category_uid")
	}
	_, explicitFA := changes["foreign_amount"]
	_, explicitFC := changes["foreign_currency"]
	if typ != "expense" && typ != "income" && typ != "asset_purchase" && typ != "return_on_investment" && !explicitFA && !explicitFC {
		delete(body, "foreign_amount")
		delete(body, "foreign_currency")
	}
	// Clearing either half of the foreign amount clears both.
	if (explicitFA && strings.TrimSpace(changes["foreign_amount"]) == "") || (explicitFC && strings.TrimSpace(changes["foreign_currency"]) == "") {
		delete(body, "foreign_amount")
		delete(body, "foreign_currency")
	}

	// Posting a planned transfer keeps its manual to_amount on any date.
	posting := curStr("status") == "planned" && helper.Normalize(changes["status"]) == "posted"

	// A cross-currency transfer with a manual rate: the server keeps the
	// stored conversion only while nothing it depends on changes; otherwise
	// it would silently switch to the ECB rate. Make the caller decide.
	if _, given := changes["to_amount"]; !given && typ == "transfer" && curStr("rate_source") == "manual" {
		dateOf := func(s string) string {
			if len(s) >= 10 {
				return s[:10]
			}
			return s
		}
		var changed []string
		for _, k := range []string{"type", "amount", "currency", "balance_uid", "to_balance_uid"} {
			if v, ok := changes[k]; ok && !strings.EqualFold(strings.TrimSpace(v), curStr(k)) {
				changed = append(changed, k)
			}
		}
		if v, ok := changes["spent_at"]; ok && !posting && dateOf(strings.TrimSpace(v)) != dateOf(curStr("spent_at")) {
			changed = append(changed, "spent_at (date)")
		}
		if len(changed) > 0 {
			return nil, fmt.Errorf("this cross-currency transfer uses a manual rate (to_amount %s %s) and you changed %s: "+
				"also send to_amount (the amount received, from the user), or to_amount \"\" to use the ECB rate instead",
				curStr("to_amount"), curStr("to_currency"), strings.Join(changed, ", "))
		}
	}
	for k, v := range body { // "" means "clear": omit it (the API treats omitted as empty)
		if strings.TrimSpace(v) == "" && k != "import_ref" {
			delete(body, k)
		}
	}
	return body, nil
}

// ---- confirm_transaction ----------------------------------------------------

func confirmTransactionTool(c *Client) Tool {
	return Tool{
		Name:  "confirm_transaction",
		Title: "Confirm a planned transaction",
		Description: "Post a planned transaction that has now happened: its balances move. " +
			"If the real amount or anything else differs, update_transaction it first. " +
			"One that is already posted is returned unchanged, so repeating is safe.",
		InputSchema: obj(map[string]any{
			"uid":      str("uid of the planned transaction."),
			"spent_at": str("Optional: when it really happened (not in the future), RFC 3339 with offset. Default: the planned time if it has passed, else now."),
			"version":  map[string]any{"type": "integer", "minimum": 1, "description": "Optional: the version you showed the user; if the transaction changed since and is still planned, nothing is written."},
		}, "uid"),
		Idempotent: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				UID     string  `json:"uid"`
				SpentAt *string `json:"spent_at"`
				Version *int64  `json:"version"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			uid, err := pathUID("uid", a.UID)
			if err != nil {
				return nil, err
			}
			ifMatch, err := versionETag(a.Version)
			if err != nil {
				return nil, err
			}
			var body any // no body: the server picks the time
			if a.SpentAt != nil && strings.TrimSpace(*a.SpentAt) != "" {
				body = map[string]string{"spent_at": *a.SpentAt}
			}
			res, err := c.do(ctx, http.MethodPost, "/api/transactions/"+uid+"/confirm", nil, body, ifMatch)
			if err != nil {
				return nil, err
			}
			return decode(res.Body)
		},
	}
}

// ---- delete_transaction -----------------------------------------------------

func deleteTransactionTool(c *Client) Tool {
	return Tool{
		Name:  "delete_transaction",
		Title: "Delete a transaction",
		Description: "Permanently delete a transaction; its effect on the balances is reversed. " +
			"Confirm with the user first (show amount, account, date and note). Deleting a balance_adjustment reverts the balance correction it recorded. " +
			"A beginning_balance cannot be deleted (edit its amount instead).",
		InputSchema: obj(map[string]any{
			"uid":     str("uid of the transaction to delete."),
			"version": map[string]any{"type": "integer", "minimum": 1, "description": "Optional: the version you showed the user; if the transaction changed since, nothing is deleted."},
		}, "uid"),
		Destructive: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				UID     string `json:"uid"`
				Version *int64 `json:"version"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, err
			}
			uid, err := pathUID("uid", a.UID)
			if err != nil {
				return nil, err
			}
			ifMatch, err := versionETag(a.Version)
			if err != nil {
				return nil, err
			}
			if _, err := c.do(ctx, http.MethodDelete, "/api/transactions/"+uid, nil, nil, ifMatch); err != nil {
				return nil, err
			}
			return map[string]any{"deleted": true, "uid": uid}, nil
		},
	}
}

// localDayStart turns a date-only filter bound (YYYY-MM-DD) into the first
// instant of that day in this machine's time zone (RFC 3339). Anything else
// is returned unchanged for the server to accept or reject.
func localDayStart(s string) string {
	d, err := timerange.ParseDay(s, time.Local)
	if err != nil {
		return s
	}
	return d.Format(time.RFC3339)
}

// localDayEnd is like localDayStart for the last instant of that day (a day
// is not always 24 hours).
func localDayEnd(s string) string {
	d, err := timerange.ParseDay(s, time.Local)
	if err != nil {
		return s
	}
	return timerange.EndOfDay(d).Format(time.RFC3339Nano)
}
