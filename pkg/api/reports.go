package api

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/posting"
	"github.com/nutmos/expensetrackr/pkg/report"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/timerange"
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
//	GET /api/reports/investment-summary  the overall return of each asset (issue #497)
func (s *Server) registerReportRoutes(api *gin.RouterGroup) {
	api.GET("/reports", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"reports": report.Catalog, "count": len(report.Catalog)})
	})
	api.GET("/reports/"+report.IncomeExpenseID, s.incomeExpenseReport)
	api.GET("/reports/"+report.AssetsLiabilitiesID, s.assetsLiabilitiesReport)
	api.GET("/reports/"+report.BalanceTransactionsID, s.balanceTransactionsReport)
	api.GET("/reports/"+report.BudgetsID, s.budgetsReport)
	api.GET("/reports/"+report.BalanceMovementID, s.balanceMovementReport)
	api.GET("/reports/"+report.InvestmentSummaryID, s.investmentSummaryReport)
}

// budgetsReport answers GET /api/reports/budgets?month=YYYY-MM&tz=: every
// expense category with a budget, and what was spent in it in that month
// (the current month by default) in the time zone tz (UTC by default).
// Expenses in other currencies are converted into the budget's currency at
// the rate of the day they were spent on. Planned expenses of the month are
// counted the same way, but apart from spent (issue #407).
func (s *Server) budgetsReport(c *gin.Context) {
	fields := map[string]string{}
	loc := queryZone(c, fields)
	now := s.Clock.Now
	start := timerange.StartOfMonth(now().In(loc))
	if raw := strings.TrimSpace(c.Query("month")); raw != "" {
		m, err := timerange.ParseMonth(raw, loc)
		if err != nil {
			fields["month"] = err.Error()
		}
		start = m
	}
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	end := timerange.EndOfMonth(start)

	ctx, user := c.Request.Context(), sessionUserUID(c)
	cats, err := s.Store.ListCategories(ctx, user, category.TypeExpense)
	if err != nil {
		internalError(c, err)
		return
	}
	out := report.Budgets{
		Report:  report.BudgetsID,
		Month:   start.Format(timerange.MonthLayout),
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
	rows, err := s.Store.SumFlows(ctx, user, store.PostedOnly, &start, &end)
	if err != nil {
		internalError(c, err)
		return
	}
	plannedRows, err := s.Store.SumFlows(ctx, user, store.PlannedOnly, &start, &end)
	if err != nil {
		internalError(c, err)
		return
	}
	defer s.reportMemo(c)() // one time budget for every budget currency
	// Spending first, so that looking up rates for planned expenses never
	// costs it a rate.
	posted := s.budgetFlows(c, cats, rows, loc, &out)
	planned := s.budgetFlows(c, cats, plannedRows, loc, &out)
	slices.SortStableFunc(out.Rates, func(a, b fx.Quote) int {
		return strings.Compare(a.To+" "+a.From+" "+a.Date, b.To+" "+b.From+" "+b.Date)
	})
	out.Budgets = report.BuildBudgets(cats, posted, planned)
	out.ConversionError = report.BudgetsConversionError(out.Budgets)
	c.JSON(http.StatusOK, out)
}

// budgetFlows is rows with the exchange rates its budgets need. Rates not yet
// in out.Rates are added to it.
func (s *Server) budgetFlows(c *gin.Context, cats []category.Category, rows []report.FlowRow, loc *time.Location, out *report.Budgets) report.BudgetFlows {
	flows := report.BudgetFlows{Rows: rows, Rates: map[string]report.DayRates{}}
	for target, days := range report.BudgetDays(cats, rows) {
		conv, r := s.dayRates(c, days, target, loc)
		for _, q := range conv.Rates {
			if !slices.Contains(out.Rates, q) {
				out.Rates = append(out.Rates, q)
			}
		}
		flows.Rates[target] = r
	}
	return flows
}

// incomeExpenseReport answers
// GET /api/reports/income-expense?from=&to=&tz=&currency= (all optional;
// dates or RFC 3339 date-times, inclusive, like the transaction list filter:
// see parseTimeRange). currency is the currency of the combined section (the
// user's base currency by default); each day's amounts are converted at
// that day's rate (the latest for today and later).
func (s *Server) incomeExpenseReport(c *gin.Context) {
	fields := map[string]string{}
	from, to := parseTimeRange(c, fields)
	target := s.reportCurrency(c, fields)
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	ctx, user := c.Request.Context(), sessionUserUID(c)
	rows, err := s.Store.SumFlows(ctx, user, store.PostedOnly, from, to)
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
		loc := time.UTC
		if to != nil {
			loc = to.Location()
		} else if from != nil {
			loc = from.Location()
		}
		var rates report.DayRates
		out.Conversion, rates = s.dayRates(c, report.FlowDays(rows, target), target, loc)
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
// exchange rates for its combined section. Daily rates not yet cached may
// take a request per day for a currency the ECB does not publish; once
// fetched they are cached for good, so later reports are fast. The HTTP
// server's WriteTimeout must stay well above it (cmd/server).
const DefaultReportFXTimeout = 30 * time.Second

// reportCurrency is the ?currency= of a report (upper-cased) or, when it is
// not set, the user's base currency. A code that is not a supported
// currency is a field error.
func (s *Server) reportCurrency(c *gin.Context, fields map[string]string) string {
	if code, _, msg := money.ParseCurrency(c.Query("currency")); code != "" {
		if msg != "" {
			fields["currency"] = msg
		}
		return code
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
	conv := &report.Conversion{Currency: target, Method: report.MethodLatest, Rates: []fx.Quote{}}
	defer s.reportMemo(c)()
	var missing []string
	for _, cur := range curs {
		if cur == target {
			continue
		}
		q, err := s.rate(c, cur, target, date, loc)
		if err != nil {
			if !errors.Is(err, fx.ErrUnsupported) && !errors.Is(err, posting.ErrNoFX) {
				logReportRateFailure(c, cur, target, err)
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

// logReportRateFailure logs a failed lookup of the rate(s) from -> to.
func logReportRateFailure(c *gin.Context, from, to string, err error) {
	requestLogger(c).WarnContext(c.Request.Context(), "report exchange rate lookup failed",
		slog.String("from", from), slog.String("to", to), slog.Any("error", err))
}

// reportMemo gives the request the rate memo of s.rate, bounded by
// DefaultReportFXTimeout, unless it has one. Call the returned func when
// done looking rates up.
func (s *Server) reportMemo(c *gin.Context) (done func()) {
	if _, ok := c.Get(fxMemoKey); ok {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), DefaultReportFXTimeout)
	c.Set(fxMemoKey, newFXMemo(ctx))
	return cancel
}

// dayRates looks up the rate into target of every currency in need on each
// of its days (YYYY-MM-DD; today and later in loc get the latest rate). On a
// failed lookup the returned Conversion has Error set and the rates are
// incomplete. Like reportRates, the lookups share the request's memo: once
// the rate service is found to be down, only cached rates are used.
func (s *Server) dayRates(c *gin.Context, need map[string][]string, target string, loc *time.Location) (*report.Conversion, report.DayRates) {
	conv := &report.Conversion{Currency: target, Method: report.MethodDaily, Rates: []fx.Quote{}}
	defer s.reportMemo(c)()
	memo := mustMemo(c)
	quotes := map[string]map[string]fx.Quote{}
	var missing []string
	for _, cur := range slices.Sorted(maps.Keys(need)) {
		if s.FX == nil {
			missing = append(missing, cur)
			continue
		}
		got, err := s.FX.RatesOn(memo.ctx, cur, target, need[cur], loc, memo.down == nil)
		if err != nil {
			if errors.Is(err, fx.ErrUnavailable) || errors.Is(err, fx.ErrBadUpstream) {
				if memo.down == nil {
					memo.down = err
				}
				logReportRateFailure(c, cur, target, err)
			}
			missing = append(missing, cur)
			continue
		}
		quotes[cur] = got
	}
	rates, used, err := report.ParseDayRates(quotes)
	conv.Rates = append(conv.Rates, used...)
	if len(missing) > 0 || err != nil {
		msg := "no exchange rate to " + target + " for " + strings.Join(missing, ", ") + "; amounts are shown per currency only"
		if len(missing) == 0 {
			msg = err.Error()
		}
		conv.Error = &msg
	}
	return conv, rates
}

func mustMemo(c *gin.Context) *fxMemo {
	v, _ := c.Get(fxMemoKey)
	return v.(*fxMemo)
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
// the current balances (hidden ones left out), per currency, by type and by
// account, and combined into currency (the user's base currency by default)
// at the latest rates.
func (s *Server) assetsLiabilitiesReport(c *gin.Context) {
	fields := map[string]string{}
	target := s.reportCurrency(c, fields)
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	all, err := s.Store.ListBalances(c.Request.Context(), sessionUserUID(c), "")
	if err != nil {
		internalError(c, err)
		return
	}
	// Hidden balances are left out of the report.
	items := slices.DeleteFunc(all, func(b balance.Balance) bool { return b.Hidden })
	now := s.Clock.Now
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
// GET /api/reports/balance-movement?balance_uid=&from=&to=&tz=&interval=&currency=&projected=:
// one balance (hidden ones included) at the end of every day, week or month
// of the range, for a line graph (issue #246). from defaults to the day of
// the balance's first transaction, to to the end of today (both in tz, UTC
// by default, or the offset of an RFC 3339 from / to without tz). interval
// is day, week, month or auto (the default: see report.AutoInterval). The
// amounts are also converted into currency (the user's base currency by
// default) at the latest rate. projected=true adds where the balance is
// heading with the planned transactions (issue #409).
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
	projected := helper.Normalize(c.Query("projected"))
	if projected != "" && projected != "true" && projected != "false" {
		fields["projected"] = "must be true or false"
	}
	target := s.reportCurrency(c, fields)
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	loc := time.UTC
	if strings.TrimSpace(queryTime(c, "tz")) != "" {
		loc = queryZone(c, fields) // already validated by parseTimeRange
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
	now := s.Clock.Now
	var end time.Time
	if to != nil {
		end = to.In(loc)
	} else {
		end = timerange.EndOfDay(now().In(loc))
		if from != nil && from.After(end) {
			end = timerange.EndOfDay(from.In(loc))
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
	var projection *report.MovementProjection // stays nil when the range ends before today
	if today := timerange.StartOfDay(now().In(loc)); projected == "true" && !end.Before(today) {
		// No From: one whose date has passed is still to come.
		planned, err := s.Store.List(ctx, user, store.ListFilter{Status: store.PlannedOnly, BalanceUID: uid, To: &end})
		if err != nil {
			internalError(c, err)
			return
		}
		projection = report.BuildMovementProjection(b, inRange, after, planned, start, end, today, interval)
	}
	var rates map[string]*big.Rat
	out.Conversion, rates = s.reportRates(c, []string{b.Currency}, target, "", loc)
	if out.Conversion.Error == nil {
		rate := rates[b.Currency]
		if b.Currency == target {
			rate = big.NewRat(1, 1)
		}
		if out.Converted, err = report.ConvertBalanceMovement(out, target, rate); err != nil {
			internalError(c, err)
			return
		}
		if projection != nil {
			if projection.Converted, err = projection.Convert(target, rate); err != nil {
				internalError(c, err)
				return
			}
		}
	}
	if projected == "true" {
		c.JSON(http.StatusOK, report.ProjectedMovement{BalanceMovement: out, Projection: projection})
		return
	}
	c.JSON(http.StatusOK, out)
}

// investmentSummaryReport answers
// GET /api/reports/investment-summary?balance_uid=&include_hidden=&currency=&tz=:
// the overall return of each other_asset over its whole life (issue #497), per
// currency and combined into currency (the user's base currency by default) at
// the latest rates. balance_uid is one or more uids separated by commas, hidden
// ones included; without it every visible asset is reported, and the hidden
// ones too with include_hidden=true. A return paid in another currency than
// its asset's is converted at the rate of its day (tz decides which day is
// today). A missing rate leaves the figures that need it null.
func (s *Server) investmentSummaryReport(c *gin.Context) {
	fields := map[string]string{}
	var uids []common_type.UID
	if raw := c.Query("balance_uid"); strings.TrimSpace(raw) != "" {
		for part := range strings.SplitSeq(raw, ",") {
			uid := common_type.NormalizeUID(part)
			if !uid.Valid() {
				fields["balance_uid"] = "must be UUIDs separated by commas (the uids of other_asset balances)"
				break
			}
			uids = append(uids, uid)
		}
	}
	includeHidden := helper.Normalize(c.Query("include_hidden"))
	if includeHidden != "" && includeHidden != "true" && includeHidden != "false" {
		fields["include_hidden"] = "must be true or false"
	}
	loc := queryZone(c, fields)
	target := s.reportCurrency(c, fields)
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}

	ctx, user := c.Request.Context(), sessionUserUID(c)
	all, err := s.Store.ListBalances(ctx, user, "")
	if err != nil {
		internalError(c, err)
		return
	}
	hidden := 0
	assets := []balance.Balance{}
	if len(uids) > 0 {
		byUID := make(map[common_type.UID]balance.Balance, len(all))
		for _, b := range all {
			byUID[b.UID] = b
		}
		slices.Sort(uids)
		for _, uid := range slices.Compact(uids) {
			b, ok := byUID[uid]
			if !ok {
				writeNotFound(c, "balance")
				return
			}
			if b.Type != balance.TypeOtherAsset {
				fields["balance_uid"] = "must be other_asset balances; " + strconv.Quote(b.Name) + " is a " + string(b.Type)
			}
			assets = append(assets, b)
		}
		if len(fields) > 0 {
			c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
			return
		}
	} else {
		for _, b := range all {
			if b.Type != balance.TypeOtherAsset {
				continue
			}
			if b.Hidden && includeHidden != "true" {
				hidden++
				continue
			}
			assets = append(assets, b)
		}
	}

	assetUIDs := make([]common_type.UID, len(assets))
	for i, b := range assets {
		assetUIDs[i] = b.UID
	}
	rows, err := s.Store.SumInvestmentFlows(ctx, user, assetUIDs)
	if err != nil {
		internalError(c, err)
		return
	}

	defer s.reportMemo(c)() // one time limit for every lookup below
	need := report.InvestmentIncomeDays(assets, rows)
	income := make(map[string]report.DayRates, len(need))
	incomeRates := []fx.Quote{}
	for _, cur := range slices.Sorted(maps.Keys(need)) {
		// When a lookup fails, the report leaves out only what needs it.
		conv, rates := s.dayRates(c, need[cur], cur, loc)
		income[cur] = rates
		incomeRates = append(incomeRates, conv.Rates...)
	}
	out := report.BuildInvestmentSummary(assets, rows, income)
	out.AsOf = s.Clock.Now().UTC().Format(time.RFC3339)
	out.HiddenCount = hidden
	out.IncomeRates = incomeRates
	if len(assets) > 0 {
		var rates map[string]*big.Rat
		out.Conversion, rates = s.reportRates(c, report.BalanceCurrencies(assets), target, "", loc)
		if out.Conversion.Error == nil {
			if err := report.CombineInvestments(&out, rows, target, rates); err != nil {
				msg := err.Error()
				out.Conversion.Error = &msg
			}
		}
	}
	c.JSON(http.StatusOK, out)
}
