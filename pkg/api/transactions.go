package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/timerange"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/validate"

	"github.com/gin-gonic/gin"
)

const (
	defaultLimit = 500
	maxLimit     = 5000
)

// attachCategory resolves e.CategoryUID (if any) among the logged-in user's
// categories and checks it matches the transaction type, and does the same
// for the category of every split. Only the uids are stored.
func (s *Server) attachCategory(c *gin.Context, e *transaction.Transaction) error {
	if len(e.Splits) > 0 {
		cats, err := s.Store.ListCategories(c.Request.Context(), sessionUserUID(c), "")
		if err != nil {
			return err
		}
		byUID := make(map[common_type.UID]category.Category, len(cats))
		for _, cat := range cats {
			byUID[cat.UID] = cat
		}
		if err := e.AttachSplitCategories(byUID); err != nil {
			return err
		}
	}
	if e.CategoryUID == nil {
		return nil
	}
	cat, err := s.Store.GetCategoryByUID(c.Request.Context(), sessionUserUID(c), *e.CategoryUID)
	if errors.Is(err, store.ErrNotFound) {
		return validate.Field("category_uid", "does not match any category")
	}
	if err != nil {
		return err
	}
	return e.AttachCategory(cat)
}

// registerTransactionRoutes mounts /api/transactions under the given group.
func (s *Server) registerTransactionRoutes(api *gin.RouterGroup) {
	api.POST("/transactions", s.createTransaction)
	api.POST("/transactions/bulk", s.bulkCreateTransactions)
	api.GET("/transactions", s.listTransactions)
	api.GET("/transactions/:uid", s.getTransaction)
	api.PUT("/transactions/:uid", s.replaceTransaction)
	api.DELETE("/transactions/:uid", s.deleteTransaction)
}

// attachPaymentBalance resolves everything a validated transaction refers to,
// among the logged-in user's records:
//
//   - balance_uid: must exist and be allowed for e.Type; sets e.Account;
//   - category_uid (if any): must exist and match the type (attachCategory);
//   - to_balance_uid (transfer, asset purchase, return on investment): must
//     exist and be allowed as destination; sets e.ToAccount;
//   - for a transfer, the cross-currency fields (convertTransfer), which may
//     fetch an exchange rate. prev is the stored transaction on PUT.
//
// It first resolves e's status and auto_post, which may depend on prev.
//
// A missing or unsuitable reference is a *validate.ValidationError on that
// field.
func (s *Server) attachPaymentBalance(c *gin.Context, e *transaction.Transaction, in transaction.CreateInput, prev *transaction.Transaction) error {
	e.ResolveStatus(in, prev)
	b, err := s.Store.GetBalanceByUID(c.Request.Context(), sessionUserUID(c), e.BalanceUID)
	if errors.Is(err, store.ErrNotFound) {
		return validate.Field("balance_uid", "does not match any balance")
	}
	if err != nil {
		return err
	}
	if err := e.AttachPaymentBalance(b); err != nil {
		return err
	}
	if err := s.attachCategory(c, e); err != nil {
		return err
	}
	if !e.Type.HasDestination() || e.ToBalanceUID == nil {
		e.ToBalanceUID, e.ToAccount = nil, nil
		return s.convertTransfer(c, e, in, b, balance.Balance{}, prev)
	}
	to, err := s.Store.GetBalanceByUID(c.Request.Context(), sessionUserUID(c), *e.ToBalanceUID)
	if errors.Is(err, store.ErrNotFound) {
		return validate.Field("to_balance_uid", "does not match any balance")
	}
	if err != nil {
		return err
	}
	if err := e.AttachDestinationBalance(to); err != nil {
		return err
	}
	return s.convertTransfer(c, e, in, b, to, prev)
}

func (s *Server) createTransaction(c *gin.Context) {
	var in transaction.CreateInput
	if !decodeBody(c, &in, true) {
		return
	}
	e, err := in.Validate()
	if err != nil {
		writeTransactionError(c, err)
		return
	}
	if err := s.attachPaymentBalance(c, &e, in, nil); err != nil {
		writeTransactionError(c, err)
		return
	}
	// Create also moves the balances (same DB transaction); a missing balance
	// or a currency mismatch comes back as a validation error (422).
	if err := s.Store.Create(c.Request.Context(), sessionUserUID(c), &e); err != nil {
		writeTransactionError(c, err)
		return
	}
	c.Header("Location", "/api/transactions/"+string(e.UID))
	setETag(c, e.Version)
	c.JSON(http.StatusCreated, e)
}

// transactions describes transactions for the optimistic-locking helpers
// (versioned).
func (s *Server) transactions() versioned[transaction.Transaction] {
	return versioned[transaction.Transaction]{
		what:    "transaction",
		version: func(e transaction.Transaction) int64 { return e.Version },
		reload: func(c *gin.Context, cur transaction.Transaction) (transaction.Transaction, error) {
			return s.Store.Get(c.Request.Context(), sessionUserUID(c), cur.ID)
		},
		writeErr: writeTransactionError,
	}
}

// replaceTransaction handles PUT: a full replace with the same rules as create.
// Omitted fields are treated as empty (so an omitted note clears it).
// Requires the client's version (If-Match or "version"): 428 if missing, 409
// if stale (checked before validation, so a stale client reloads first).
func (s *Server) replaceTransaction(c *gin.Context) {
	cur, ok := s.resolveTransaction(c)
	if !ok {
		return
	}
	var in transaction.CreateInput
	if !decodeBody(c, &in, true) {
		return
	}
	version, ok := clientVersion(c, in.Version, true)
	if !ok {
		return
	}
	if s.transactions().stale(c, cur, version) {
		return
	}
	validate := in.Validate
	switch cur.Type {
	case transaction.BalanceAdjustment:
		// Editable, but it stays a balance adjustment (see ValidateAdjustment).
		validate = in.ValidateAdjustment
	case transaction.BeginningBalance:
		// Editable, but it stays the beginning balance of its balance.
		validate = in.ValidateBeginningBalance
	}
	next, err := validate()
	if err != nil {
		writeTransactionError(c, err)
		return
	}
	if in.ImportRef == nil { // omitted: keep the stored ref ("" clears it)
		next.ImportRef = cur.ImportRef
	}
	if err := s.attachPaymentBalance(c, &next, in, &cur); err != nil {
		writeTransactionError(c, err)
		return
	}
	// Create-like failures (e.g. a currency mismatch with a balance) are 422.
	s.transactions().save(c, cur, version, func() (transaction.Transaction, error) {
		return s.Store.UpdateWith(c.Request.Context(), sessionUserUID(c), cur.ID, store.WriteOptions{Version: version}, func(transaction.Transaction) (transaction.Transaction, error) {
			return next, nil
		})
	})
}

func (s *Server) listTransactions(c *gin.Context) {
	f, fields := parseListFilter(c)
	if len(fields) > 0 {
		c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters", Fields: fields})
		return
	}
	items, next, err := s.Store.ListPage(c.Request.Context(), sessionUserUID(c), f)
	if err != nil {
		internalError(c, err)
		return
	}
	// next_cursor is null on the last page; otherwise pass it back as
	// ?cursor= (with the same filters) to get the next page.
	var nextCursor *string
	if next != nil {
		s := next.String()
		nextCursor = &s
	}
	c.JSON(http.StatusOK, gin.H{"transactions": items, "count": len(items), "next_cursor": nextCursor})
}

// maxSearchLen is the longest ?q= accepted, in characters.
const maxSearchLen = 200

// listStatuses are the values of GET /api/transactions?status=.
var listStatuses = map[string]store.StatusFilter{
	string(transaction.Posted):  store.PostedOnly,
	string(transaction.Planned): store.PlannedOnly,
	"all":                       store.AnyStatus,
}

// parseListFilter reads the GET /api/transactions query (from, to, status, type,
// category_uid, balance_uid, q, limit, cursor) into a store.ListFilter. Invalid parameters are
// returned as field messages (the handler answers 400 with them).
func parseListFilter(c *gin.Context) (store.ListFilter, map[string]string) {
	fields := map[string]string{}
	var f store.ListFilter

	f.From, f.To = parseTimeRange(c, fields)

	if raw := helper.Normalize(c.Query("status")); raw != "" {
		if st, ok := listStatuses[raw]; ok {
			f.Status = st
		} else {
			fields["status"] = "must be one of: posted, planned, all"
		}
	}

	if raw := c.Query("type"); raw != "" {
		if t, ok := transaction.ParseFilterType(raw); ok {
			f.Type = t
		} else {
			fields["type"] = "must be one of: expense, income, transfer, asset_purchase, return_on_investment, asset_sale, repay_debt, balance_adjustment, beginning_balance"
		}
	}

	if raw := common_type.NormalizeUID(c.Query("category_uid")); raw != "" {
		if raw.Valid() {
			f.CategoryUID = raw
		} else {
			fields["category_uid"] = "must be a UUID"
		}
	}

	if raw := common_type.NormalizeUID(c.Query("balance_uid")); raw != "" {
		if raw.Valid() {
			f.BalanceUID = raw
		} else {
			fields["balance_uid"] = "must be a UUID"
		}
	}

	if raw := strings.TrimSpace(c.Query("q")); raw != "" {
		if utf8.RuneCountInString(raw) > maxSearchLen {
			fields["q"] = fmt.Sprintf("must be at most %d characters", maxSearchLen)
		} else if len(store.SearchTerms(raw)) > store.MaxSearchTerms {
			fields["q"] = fmt.Sprintf("must have at most %d words", store.MaxSearchTerms)
		} else {
			f.Search = raw
		}
	}

	if raw := strings.TrimSpace(c.Query("cursor")); raw != "" {
		if cur, err := store.ParseListCursor(raw); err == nil {
			f.After = &cur
		} else {
			fields["cursor"] = "is not a cursor from this API (use next_cursor from the previous page)"
		}
	}

	f.Limit = defaultLimit
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxLimit {
			fields["limit"] = fmt.Sprintf("must be an integer between 1 and %d", maxLimit)
		} else {
			f.Limit = n
		}
	}
	return f, fields
}

// parseTimeRange reads the optional ?from= and ?to= query parameters
// (inclusive bounds, see timerange.ParseBound). A plain date means the whole
// day in the time zone named by the optional ?tz= (queryZone; default UTC).
// Problems are added to fields.
func parseTimeRange(c *gin.Context, fields map[string]string) (from, to *time.Time) {
	loc := queryZone(c, fields)
	parseBound := func(name string, end bool) *time.Time {
		raw := strings.TrimSpace(queryTime(c, name))
		if raw == "" {
			return nil
		}
		t, err := timerange.ParseBound(raw, loc, end)
		if err != nil {
			fields[name] = err.Error()
			return nil
		}
		return &t
	}
	from, to = parseBound("from", false), parseBound("to", true)
	if from != nil && to != nil && from.After(*to) {
		fields["to"] = "must not be earlier than from"
	}
	return from, to
}

// queryZone reads the optional ?tz= query parameter (timerange.ParseZone):
// UTC when absent. An invalid value is added to fields and UTC returned.
func queryZone(c *gin.Context, fields map[string]string) *time.Location {
	raw := strings.TrimSpace(queryTime(c, "tz"))
	if raw == "" {
		return time.UTC
	}
	loc, err := timerange.ParseZone(raw)
	if err != nil {
		fields["tz"] = err.Error()
		return time.UTC
	}
	return loc
}

// queryTime is the raw ?name= timestamp. An unencoded "+08:00" in a query
// string decodes to " 08:00"; RFC 3339 never contains spaces, so the plus
// sign is restored.
func queryTime(c *gin.Context, name string) string {
	return strings.ReplaceAll(c.Query(name), " ", "+")
}

func (s *Server) getTransaction(c *gin.Context) {
	e, ok := s.resolveTransaction(c)
	if !ok {
		return
	}
	setETag(c, e.Version)
	c.JSON(http.StatusOK, e)
}

// deleteTransaction handles DELETE and reverses the transaction's balance
// effect. An If-Match header is optional; if sent and stale the answer is 409.
func (s *Server) deleteTransaction(c *gin.Context) {
	cur, ok := s.resolveTransaction(c)
	if !ok {
		return
	}
	version, ok := clientVersion(c, nil, false)
	if !ok {
		return
	}
	if err := s.Store.DeleteWith(c.Request.Context(), sessionUserUID(c), cur.ID, store.WriteOptions{Version: version}); err != nil {
		s.transactions().fail(c, cur, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// resolveTransaction loads /api/transactions/:uid. Only the UUID uid is
// accepted: a malformed value is 400, an unknown uid is 404.
func (s *Server) resolveTransaction(c *gin.Context) (transaction.Transaction, bool) {
	return resolve(c, "transaction", s.Store.GetByUID)
}
