package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/posting"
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

// registerTransactionRoutes mounts /api/transactions under the given group.
func (s *Server) registerTransactionRoutes(api *gin.RouterGroup) {
	api.POST("/transactions", s.createTransaction)
	api.POST("/transactions/bulk", s.bulkCreateTransactions)
	api.GET("/transactions", s.listTransactions)
	api.GET("/transactions/:uid", s.getTransaction)
	api.PUT("/transactions/:uid", s.replaceTransaction)
	api.POST("/transactions/:uid/confirm", s.confirmTransaction)
	api.DELETE("/transactions/:uid", s.deleteTransaction)
}

// attachPaymentBalance is posting.Attach for the logged-in user, looking
// rates up through s.rate so they are cached and, in a bulk request, memoized
// and time-bounded.
func (s *Server) attachPaymentBalance(c *gin.Context, e *transaction.Transaction, in transaction.CreateInput, prev *transaction.Transaction) error {
	return posting.Attach(c.Request.Context(), s.Store, sessionUserUID(c), e, in, prev, func(from, to, date string, loc *time.Location) (fx.Quote, error) {
		return s.rate(c, from, to, date, loc)
	})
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

// confirmInput is the optional body of POST /api/transactions/:uid/confirm.
type confirmInput struct {
	// SpentAt is when it really happened; nil means omitted.
	SpentAt *string `json:"spent_at"`
}

// confirmTransaction handles POST .../confirm: a planned transaction is posted
// now, as it is. One that is already posted is returned unchanged, whatever
// version the client sends, so a repeated request or a race with the posting
// job moves money once. If-Match is optional (409 if stale).
func (s *Server) confirmTransaction(c *gin.Context) {
	cur, ok := s.resolveTransaction(c)
	if !ok {
		return
	}
	var in confirmInput
	if !decodeOptionalBody(c, &in) {
		return
	}
	version, ok := clientVersion(c, nil, false)
	if !ok {
		return
	}
	if cur.Status == transaction.Posted {
		writeConfirmed(c, cur)
		return
	}
	if version != 0 && version != cur.Version {
		s.confirmConflict(c, cur)
		return
	}
	spentAt, err := s.confirmTime(cur, in)
	if err != nil {
		writeTransactionError(c, err)
		return
	}
	poster := posting.Poster{Store: s.Store, FX: s.FX}
	posted, err := poster.Post(c.Request.Context(), sessionUserUID(c), cur, spentAt)
	if errors.Is(err, store.ErrVersionConflict) {
		s.confirmConflict(c, cur)
		return
	}
	if err != nil {
		writeTransactionError(c, err)
		return
	}
	writeConfirmed(c, posted)
}

// confirmClockSkew is how far ahead of the server a confirmed spent_at may be:
// clients send their own clock's "now".
const confirmClockSkew = 5 * time.Minute

// confirmTime is the spent_at to post cur with: the one sent (it has happened,
// so not a future one), else nil (keep the planned time) if that has passed,
// else now in the planned offset.
func (s *Server) confirmTime(cur transaction.Transaction, in confirmInput) (*time.Time, error) {
	now := s.Clock.Now()
	if in.SpentAt != nil {
		t, err := transaction.ParseTimestamp(*in.SpentAt)
		if err != nil {
			return nil, validate.NewFieldError("spent_at", err.Error())
		}
		if t.After(now.Add(confirmClockSkew)) {
			return nil, validate.NewFieldError("spent_at", "cannot be in the future: confirming means it has happened")
		}
		return &t, nil
	}
	if !cur.SpentTime.After(now) {
		return nil, nil
	}
	_, offset := cur.SpentTime.Zone()
	now = now.In(time.FixedZone("", offset))
	return &now, nil
}

// confirmConflict answers a confirm of cur, which changed since it was read:
// 200 if it has been posted meanwhile, else 409.
func (s *Server) confirmConflict(c *gin.Context, cur transaction.Transaction) {
	now, err := s.transactions().reload(c, cur)
	if err != nil {
		writeTransactionError(c, err)
		return
	}
	if now.Status == transaction.Posted {
		writeConfirmed(c, now)
		return
	}
	writeVersionConflict(c, "transaction", now, now.Version)
}

func writeConfirmed(c *gin.Context, e transaction.Transaction) {
	setETag(c, e.Version)
	c.JSON(http.StatusOK, e)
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
		if msg := validate.BadText(raw); msg != "" {
			fields["q"] = msg
		} else if utf8.RuneCountInString(raw) > maxSearchLen {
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
