package api

import (
	"context"
	"errors"
	"log"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/report"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/user"

	"github.com/gin-gonic/gin"
)

// registerReportRoutes mounts the read-only reports (issue #136):
//
//	GET /api/reports                     the available report types
//	GET /api/reports/income-expense      income and expenses in a time range
//	GET /api/reports/assets-liabilities  current assets and liabilities
//	GET /api/reports/balance-transactions  one balance's transactions (issue #160)
//	GET /api/reports/budgets             category budgets vs spending in a month (issue #250)
//	GET /api/reports/balance-movement    one balance over time, for a line graph (issue #246)
func (s *Server) registerReportRoutes(api *gin.RouterGroup) {
	api.GET("/reports", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"reports": report.Catalog, "count": len(report.Catalog)})
	})
	api.GET("/reports/"+report.IncomeExpenseID, s.incomeExpenseReport)
	api.GET("/reports/"+report.AssetsLiabilitiesID, s.assetsLiabilitiesReport)
	api.GET("/reports/"+report.BalanceTransactionsID, s.balanceTransactionsReport)
	api.GET("/reports/"+report.BudgetsID, s.budgetsReport)
	api.GET("/reports/"+report.BalanceMovementID, s.balanceMovementReport)
}

// budgetsReport answers GET /api/reports/budgets?month=YYYY-MM&tz=: every
// expense category with a budget, and what was spent in it in that month
// (the current month by default) in the time zone tz (UTC by default).
// Expenses in other currencies are converted into the budget's currency at
// the rates of the month's last day (the latest while it is not yet past).
func (s *Server) budgetsReport(c *gin.Context) {
	fields := map[string]string{}
	loc := time.UTC
	if raw := strings.TrimSpace(queryTime(c, "tz")); raw != "" {
		if l, err := parseZone(raw); err != nil {
			fields["tz"] = err.Error()
		} else {
			loc = l
		}
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	start := now().In(loc)
	start = time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, loc)
	if raw := strings.TrimSpace(c.Query("month")); raw != "" {
		m, err := time.ParseInLocation("2006-01", raw, loc)
		if err != nil {
			fields["month"] = "must be a month as YYYY-MM, e.g. 2026-11"
		}
		start = m
	}
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	end := time.Date(start.Year(), start.Month()+1, 1, 0, 0, 0, 0, loc).Add(-time.Nanosecond)

	ctx, user := c.Request.Context(), sessionUserUID(c)
	cats, err := s.Store.ListCategories(ctx, user, category.TypeExpense)
	if err != nil {
		internalError(c, err)
		return
	}
	out := report.Budgets{
		Report:  report.BudgetsID,
		Month:   start.Format("2006-01"),
		From:    start.Format(time.RFC3339),
		To:      end.Format(time.RFC3339Nano),
		Budgets: []report.BudgetStatus{},
		Rates:   []fx.Quote{},
	}
	budgeted := false
	for _, cat := range cats {
		budgeted = budgeted || cat.HasBudget()
	}
	if !budgeted {
		c.JSON(http.StatusOK, out)
		return
	}
	rows, err := s.Store.SumFlows(ctx, user, &start, &end)
	if err != nil {
		internalError(c, err)
		return
	}
	rates := map[string]map[string]*big.Rat{}
	for target, curs := range report.BudgetCurrencies(cats, rows) {
		conv, r := s.reportRates(c, curs, target, end.Format(time.DateOnly), loc)
		out.Rates = append(out.Rates, conv.Rates...)
		rates[target] = r
	}
	slices.SortFunc(out.Rates, func(a, b fx.Quote) int {
		return strings.Compare(a.To+" "+a.From, b.To+" "+b.From)
	})
	out.Budgets = report.BuildBudgets(cats, rows, rates)
	c.JSON(http.StatusOK, out)
}

// incomeExpenseReport answers
// GET /api/reports/income-expense?from=&to=&tz=&currency= (all optional;
// dates or RFC 3339 date-times, inclusive, like the transaction list filter:
// see parseTimeRange). currency is the currency of the combined section (the
// user's base currency by default); its rates are those of the to date (the
// latest when to is not set or not yet past).
func (s *Server) incomeExpenseReport(c *gin.Context) {
	fields := map[string]string{}
	from, to := parseTimeRange(c, fields)
	target := s.reportCurrency(c, fields)
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	ctx, user := c.Request.Context(), sessionUserUID(c)
	rows, err := s.Store.SumFlows(ctx, user, from, to)
	if err != nil {
		internalError(c, err)
		return
	}
	cats, err := s.Store.ListCategories(ctx, user, "")
	if err != nil {
		internalError(c, err)
		return
	}
	names := make(map[common_type.UID]string, len(cats))
	for _, cat := range cats {
		names[cat.UID] = cat.Name
	}
	out := report.IncomeExpense{
		Report:     report.IncomeExpenseID,
		From:       echoTime(c, from, "from"),
		To:         echoTime(c, to, "to"),
		Currencies: report.BuildIncomeExpense(rows, names),
	}
	if len(out.Currencies) > 0 {
		date, loc := "", time.UTC
		if to != nil {
			date, loc = to.Format(time.DateOnly), to.Location()
		}
		var rates map[string]*big.Rat
		out.Conversion, rates = s.reportRates(c, report.FlowCurrencies(rows), target, date, loc)
		if out.Conversion.Error == nil {
			var err error
			if out.Combined, err = report.CombineIncomeExpense(rows, names, target, rates); err != nil {
				msg := err.Error()
				out.Conversion.Error = &msg
			}
		}
	}
	c.JSON(http.StatusOK, out)
}

// DefaultReportFXTimeout bounds the time one report request spends fetching
// exchange rates for its combined section.
const DefaultReportFXTimeout = 10 * time.Second

// reportCurrency is the ?currency= of a report (upper-cased) or, when it is
// not set, the user's base currency. A code that is not a supported
// currency is a field error.
func (s *Server) reportCurrency(c *gin.Context, fields map[string]string) string {
	if raw := strings.ToUpper(strings.TrimSpace(c.Query("currency"))); raw != "" {
		if _, ok := money.MinorUnits(raw); !ok {
			fields["currency"] = "must be a supported ISO 4217 currency code (see /api/currencies)"
		}
		return raw
	}
	if u, ok := currentUser(c); ok {
		return u.Preferences.WithDefaults().BaseCurrency
	}
	return (user.UserPreferences{}).WithDefaults().BaseCurrency
}

// reportRates looks up the rate into target of every currency in curs other
// than target, for date (YYYY-MM-DD in loc; "" = latest). On a failed lookup
// the returned Conversion has Error set and the rates are incomplete.
// Lookups share one memo (see s.rate), so an unreachable Frankfurter costs
// one attempt, and rates already cached keep working.
func (s *Server) reportRates(c *gin.Context, curs []string, target, date string, loc *time.Location) (*report.Conversion, map[string]*big.Rat) {
	conv := &report.Conversion{Currency: target, Rates: []fx.Quote{}}
	if _, ok := c.Get(fxMemoKey); !ok {
		ctx, cancel := context.WithTimeout(c.Request.Context(), DefaultReportFXTimeout)
		defer cancel()
		c.Set(fxMemoKey, newFXMemo(ctx))
	}
	var missing []string
	for _, cur := range curs {
		if cur == target {
			continue
		}
		q, err := s.rate(c, cur, target, date, loc)
		if err != nil {
			if !errors.Is(err, fx.ErrUnsupported) && !errors.Is(err, errNoFX) {
				log.Printf("report exchange rate %s->%s: %v", cur, target, err)
			}
			missing = append(missing, cur)
			continue
		}
		conv.Rates = append(conv.Rates, q)
	}
	rates, err := report.ParseRates(conv.Rates)
	if len(missing) > 0 || err != nil {
		msg := "no exchange rate to " + target + " for " + strings.Join(missing, ", ") + "; amounts are shown per currency only"
		if len(missing) == 0 {
			msg = err.Error()
		}
		conv.Error = &msg
	}
	return conv, rates
}

// echoTime is the ?name= filter as sent, or nil when t (its parsed value)
// is nil.
func echoTime(c *gin.Context, t *time.Time, name string) *string {
	if t == nil {
		return nil
	}
	v := queryTime(c, name)
	return &v
}

// balanceTransactionsReport answers
// GET /api/reports/balance-transactions?balance_uid=&from=&to=: a statement
// of one balance (hidden ones included). balance_uid is required; from and
// to (and tz) are optional, inclusive bounds like the other reports.
func (s *Server) balanceTransactionsReport(c *gin.Context) {
	fields := map[string]string{}
	uid := common_type.NormalizeUID(c.Query("balance_uid"))
	if strings.TrimSpace(c.Query("balance_uid")) == "" {
		fields["balance_uid"] = "is required"
	} else if !uid.Valid() {
		fields["balance_uid"] = "must be a UUID (the uid of a balance)"
	}
	from, to := parseTimeRange(c, fields)
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	ctx, user := c.Request.Context(), sessionUserUID(c)
	b, err := s.Store.GetBalanceByUID(ctx, user, uid)
	if errors.Is(err, store.ErrNotFound) {
		writeNotFound(c, "balance")
		return
	}
	if err != nil {
		internalError(c, err)
		return
	}
	inRange, err := s.Store.List(ctx, user, store.ListFilter{BalanceUID: uid, From: from, To: to})
	if err != nil {
		internalError(c, err)
		return
	}
	slices.Reverse(inRange) // the store lists newest first; ties keep id order
	var after []transaction.Transaction
	if to != nil {
		// Strictly after the range. Postgres keeps microseconds, so step one
		// microsecond past the (truncated) inclusive bound.
		next := to.Truncate(time.Microsecond).Add(time.Microsecond)
		if after, err = s.Store.List(ctx, user, store.ListFilter{BalanceUID: uid, From: &next}); err != nil {
			internalError(c, err)
			return
		}
	}
	cats, err := s.Store.ListCategories(ctx, user, "")
	if err != nil {
		internalError(c, err)
		return
	}
	names := make(map[common_type.UID]string, len(cats))
	for _, cat := range cats {
		names[cat.UID] = cat.Name
	}
	out := report.BuildBalanceTransactions(b, inRange, after, names)
	out.From, out.To = echoTime(c, from, "from"), echoTime(c, to, "to")
	c.JSON(http.StatusOK, out)
}

// assetsLiabilitiesReport answers GET /api/reports/assets-liabilities?currency=:
// the current balances, per currency, by type and by account, and combined
// into currency (the user's base currency by default) at the latest rates.
func (s *Server) assetsLiabilitiesReport(c *gin.Context) {
	fields := map[string]string{}
	target := s.reportCurrency(c, fields)
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	items, err := s.Store.ListBalances(c.Request.Context(), sessionUserUID(c), "")
	if err != nil {
		internalError(c, err)
		return
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	out := report.AssetsLiabilities{
		Report:     report.AssetsLiabilitiesID,
		AsOf:       now().UTC().Format(time.RFC3339),
		Currencies: report.BuildAssetsLiabilities(items),
	}
	if len(out.Currencies) > 0 {
		var rates map[string]*big.Rat
		out.Conversion, rates = s.reportRates(c, report.BalanceCurrencies(items), target, "", time.UTC)
		if out.Conversion.Error == nil {
			if out.Combined, err = report.CombineAssetsLiabilities(items, target, rates); err != nil {
				msg := err.Error()
				out.Conversion.Error = &msg
			}
		}
	}
	c.JSON(http.StatusOK, out)
}

// balanceMovementReport answers
// GET /api/reports/balance-movement?balance_uid=&from=&to=&tz=&interval=:
// one balance (hidden ones included) at the end of every day, week or month
// of the range, for a line graph (issue #246). from defaults to the day of
// the balance's first transaction, to to the end of today (both in tz, UTC
// by default, or the offset of an RFC 3339 from / to without tz). interval
// is day, week, month or auto (the default: see report.AutoInterval).
func (s *Server) balanceMovementReport(c *gin.Context) {
	fields := map[string]string{}
	uid := common_type.NormalizeUID(c.Query("balance_uid"))
	if strings.TrimSpace(c.Query("balance_uid")) == "" {
		fields["balance_uid"] = "is required"
	} else if !uid.Valid() {
		fields["balance_uid"] = "must be a UUID (the uid of a balance)"
	}
	from, to := parseTimeRange(c, fields)
	interval := strings.ToLower(strings.TrimSpace(c.Query("interval")))
	if interval == "" {
		interval = report.IntervalAuto
	} else if !slices.Contains(report.Intervals, interval) {
		fields["interval"] = "must be one of " + strings.Join(report.Intervals, ", ")
	}
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	loc := time.UTC
	if raw := strings.TrimSpace(queryTime(c, "tz")); raw != "" {
		loc, _ = parseZone(raw) // already validated by parseTimeRange
	} else if from != nil {
		loc = from.Location()
	} else if to != nil {
		loc = to.Location()
	}

	ctx, user := c.Request.Context(), sessionUserUID(c)
	b, err := s.Store.GetBalanceByUID(ctx, user, uid)
	if errors.Is(err, store.ErrNotFound) {
		writeNotFound(c, "balance")
		return
	}
	if err != nil {
		internalError(c, err)
		return
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	var end time.Time
	if to != nil {
		end = to.In(loc)
	} else {
		t := now().In(loc)
		end = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc).Add(-time.Nanosecond)
		if from != nil && from.After(end) {
			f := from.In(loc)
			end = time.Date(f.Year(), f.Month(), f.Day()+1, 0, 0, 0, 0, loc).Add(-time.Nanosecond)
		}
	}
	inRange, err := s.Store.List(ctx, user, store.ListFilter{BalanceUID: uid, From: from, To: &end})
	if err != nil {
		internalError(c, err)
		return
	}
	// Strictly after the range (Postgres keeps microseconds).
	next := end.Truncate(time.Microsecond).Add(time.Microsecond)
	after, err := s.Store.List(ctx, user, store.ListFilter{BalanceUID: uid, From: &next})
	if err != nil {
		internalError(c, err)
		return
	}
	var start time.Time
	if from != nil {
		start = from.In(loc)
	} else {
		// The day of the first transaction (the store lists newest first),
		// or of the range's end when there is none.
		first := end
		for _, tx := range inRange {
			if tx.SpentTime.Before(first) {
				first = tx.SpentTime
			}
		}
		first = first.In(loc)
		start = time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc)
	}
	if interval == report.IntervalAuto {
		interval = report.AutoInterval(start, end)
	}
	out, err := report.BuildBalanceMovement(b, inRange, after, start, end, interval)
	if errors.Is(err, report.ErrTooManyPoints) {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: map[string]string{
			"interval": "the range has " + err.Error() + "; pick a longer interval or a shorter range",
		}})
		return
	}
	if err != nil {
		internalError(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}
