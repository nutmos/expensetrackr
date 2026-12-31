package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/user"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// Create inserts a validated transaction as a new row in transactions owned by
// userUID, fills in UID, ID, CreatedAt and Version (1), and moves the
// referenced balances (see applyBalanceEffects), all in one database
// transaction. A referenced balance that is missing, owned by another user, or
// in another currency is a *validate.ValidationError and nothing is written.
// An empty Status means posted; a planned transaction moves no balance (see
// setStatus).
func (s *Store) Create(ctx context.Context, userUID string, e *transaction.Transaction) error {
	if e.Type.ServerRecorded() {
		return ErrReadOnly
	}
	if err := checkFX(*e); err != nil {
		return err
	}
	if err := checkForeign(*e); err != nil {
		return err
	}
	if err := checkCharges(*e); err != nil {
		return err
	}
	if err := checkSaleResult(*e); err != nil {
		return err
	}
	if err := checkSplits(*e); err != nil {
		return err
	}
	var next transaction.Transaction
	err := s.inTx(ctx, "insert transaction", func(tx *sql.Tx) error {
		if _, err := lockBalances(ctx, tx, userUID, e); err != nil {
			return err
		}
		var err error
		next, err = insertTx(ctx, tx, userUID, *e, s.nowRFC3339())
		return err
	})
	if err != nil {
		return err
	}
	*e = next
	return nil
}

// insertTx inserts e (already validated, not a server-recorded type) inside
// tx, applies its balance effects and moves the beginning balances of its
// balances back to its date when it is earlier. A planned e does none of that
// until it is posted (see setStatus). The caller must hold the
// locks on e's balances (lockBalances). A duplicate (balance_uid, import_ref) is a
// *DuplicateImportRefError.
func insertTx(ctx context.Context, tx *sql.Tx, userUID string, e transaction.Transaction, now string) (transaction.Transaction, error) {
	scale, ok := money.MinorUnits(e.Currency)
	if !ok {
		return e, fmt.Errorf("unknown currency %q", e.Currency)
	}
	uid, err := common_type.NewUID()
	if err != nil {
		return e, err
	}
	next := e
	next.UID, next.CreatedAt, next.UpdatedAt, next.Version = uid, now, nil, 1
	if err := setStatus(&next, nil); err != nil {
		return e, err
	}
	next.Scale, next.ToScale = scale, toScale(next)
	var id int64
	err = writeChecked(ctx, tx, next, "insert transaction", func() error {
		return tx.QueryRowContext(ctx,
			`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, account, to_balance_uid, to_account, category_uid, spent_at, spent_at_utc, note, created_at, version, status, auto_post, balance_applied,
			                           to_amount_minor, to_amount_scale, to_currency, exchange_rate, rate_source, rate_date, import_ref,
			                           foreign_amount_minor, foreign_amount_scale, foreign_currency, interest_amount_minor, fee_amount_minor,
			                           gain_loss_minor, entire_asset_sale, splits, close_account)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, 1, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34)
			 RETURNING id`,
			append(append(append(append([]any{next.UID, userUID, string(next.Type), next.AmountMinor, scale, next.Currency, next.BalanceUID, next.Account, next.ToBalanceUID, next.ToAccount, next.CategoryUID, next.SpentAt, spentUTC(next), next.Note, next.CreatedAt,
				string(next.Status), next.AutoPost, next.AdjustsBalances},
				fxArgs(next)...), next.ImportRef), foreignArgs(next)...), next.InterestAmountMinor, next.FeeAmountMinor, next.GainLossMinor, next.EntireAssetSale, splitsArg(next), next.CloseAccount)...).Scan(&id)
	})
	if err != nil {
		return e, err
	}
	next.ID = id
	if err := applyBalanceEffects(ctx, tx, userUID, nil, &next, now); err != nil {
		return e, err
	}
	if err := applyPostedSideEffects(ctx, tx, userUID, next, now); err != nil {
		return e, err
	}
	return next, nil
}

// setStatus fills in the status fields of next before it is written; cur is
// the stored row, nil on create. An empty Status keeps cur's status and
// AutoPost (posted on create). A planned transaction is never in its
// balances: AdjustsBalances is false until it is posted, so
// applyBalanceEffects applies its effect when it is posted and reverses it
// when it is planned again. AutoPost is always false once posted.
func setStatus(next, cur *transaction.Transaction) error {
	if next.Status == "" {
		next.Status, next.AutoPost = transaction.Posted, false
		if cur != nil {
			next.Status, next.AutoPost = cur.Status, cur.AutoPost
		}
	}
	if !next.Status.Valid() {
		return validate.NewFieldError("status", fmt.Sprintf("must be one of: %s, %s", transaction.Posted, transaction.Planned))
	}
	if next.Status == transaction.Planned {
		if !next.Type.CanBePlanned() {
			return validate.NewFieldError("status", fmt.Sprintf("a %s cannot be planned", next.Type))
		}
		next.AdjustsBalances = false
		return nil
	}
	next.AutoPost = false
	// A posted row that never moved its balances stays that way.
	next.AdjustsBalances = cur == nil || cur.Status == transaction.Planned || cur.AdjustsBalances
	return nil
}

// applyPostedSideEffects does what saving a posted transaction changes besides
// the amounts: it hides the balance e closes and moves beginning balances back
// to e's date. A planned e changes nothing yet.
func applyPostedSideEffects(ctx context.Context, tx *sql.Tx, userUID string, e transaction.Transaction, now string) error {
	if e.Status == transaction.Planned {
		return nil
	}
	if err := hideClosedBalance(ctx, tx, userUID, e, now); err != nil {
		return err
	}
	return pullBeginningBalances(ctx, tx, userUID, e, now)
}

// StatusFilter selects transactions by status. The zero value is PostedOnly,
// so a query that does not choose never counts a planned transaction.
type StatusFilter int

const (
	PostedOnly StatusFilter = iota
	PlannedOnly
	AnyStatus
)

// cond is the SQL condition of f, starting with AND ("" for AnyStatus). An
// unknown filter means posted, like the zero value.
func (f StatusFilter) cond() string {
	switch f {
	case AnyStatus:
		return ""
	case PlannedOnly:
		return ` AND status = '` + string(transaction.Planned) + `'`
	default:
		return ` AND status = '` + string(transaction.Posted) + `'`
	}
}

// ListFilter restricts List results. Zero values mean "no restriction",
// except Status: planned transactions are listed only on request.
type ListFilter struct {
	Status      StatusFilter
	From        *time.Time       // inclusive
	To          *time.Time       // inclusive
	Type        transaction.Type // "" = all
	CategoryUID common_type.UID  // "" = all
	// BalanceUID matches transactions that use the balance as source
	// (balance_uid) or destination (to_balance_uid). "" = all.
	BalanceUID common_type.UID
	// Search is free text (see SearchTerms): every word must appear in at
	// least one searchable field of the transaction. "" = all.
	Search string
	// After continues a listing: only rows strictly after this position in
	// the list order (spent_at_utc DESC, id DESC). nil = from the start.
	After *ListCursor
	Limit int
}

// ListCursor is a position in the transaction list order (spent_at_utc
// DESC, id DESC): keyset pagination, so pages stay consistent while rows
// are added or deleted.
type ListCursor struct {
	SpentAtUnix int64
	ID          int64
}

// cursorVersion prefixes encoded cursors so the format can change later.
const cursorVersion = "1"

// ErrBadCursor is returned by ParseListCursor for a malformed cursor.
var ErrBadCursor = errors.New("invalid cursor")

// String encodes the cursor as an opaque URL-safe token.
func (c ListCursor) String() string {
	raw := cursorVersion + "." + strconv.FormatInt(c.SpentAtUnix, 10) + "." + strconv.FormatInt(c.ID, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// ParseListCursor decodes a token made by ListCursor.String.
func ParseListCursor(s string) (ListCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return ListCursor{}, ErrBadCursor
	}
	parts := strings.Split(string(b), ".")
	if len(parts) != 3 || parts[0] != cursorVersion {
		return ListCursor{}, ErrBadCursor
	}
	at, err1 := strconv.ParseInt(parts[1], 10, 64)
	id, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || id < 1 {
		return ListCursor{}, ErrBadCursor
	}
	return ListCursor{SpentAtUnix: at, ID: id}, nil
}

// cursorOf is the list position of e.
func cursorOf(e transaction.Transaction) ListCursor {
	return ListCursor{SpentAtUnix: e.SpentTime.Unix(), ID: e.ID}
}

const selectCols = `id, uid, type, amount_minor, amount_scale, currency, balance_uid, account, to_balance_uid, to_account, category_uid, spent_at, note, created_at, updated_at, version, balance_applied, adjustment_direction,
	to_amount_minor, to_amount_scale, to_currency, exchange_rate, rate_source, rate_date, import_ref,
	foreign_amount_minor, foreign_amount_scale, foreign_currency, interest_amount_minor, fee_amount_minor,
	gain_loss_minor, entire_asset_sale, splits, close_account, status, auto_post`

// List returns rows from transactions owned by userUID, newest first (by spend
// time, then ID). Only posted ones unless f.Status says otherwise.
func (s *Store) List(ctx context.Context, userUID string, f ListFilter) ([]transaction.Transaction, error) {
	query := `SELECT ` + selectCols + ` FROM transactions WHERE user_uid = $1` + f.Status.cond()
	args := []any{userUID}
	// arg appends v and returns its placeholder ($2, $3, ...).
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if f.From != nil {
		query += ` AND spent_at_utc >= ` + arg(f.From.UTC())
	}
	if f.To != nil {
		query += ` AND spent_at_utc <= ` + arg(f.To.UTC())
	}
	if f.CategoryUID != "" {
		query += ` AND ` + categoryCond(arg(f.CategoryUID), arg(splitCategoryJSON(f.CategoryUID)))
	}
	if f.Type != "" {
		query += ` AND type = ` + arg(string(f.Type))
	}
	if f.BalanceUID != "" {
		p := arg(f.BalanceUID)
		query += ` AND (balance_uid = ` + p + ` OR to_balance_uid = ` + p + `)`
	}
	for _, term := range SearchTerms(f.Search) {
		query += ` AND ` + searchCond(term, arg)
	}
	if f.After != nil {
		query += ` AND (spent_at_utc, id) < (` + arg(time.Unix(f.After.SpentAtUnix, 0).UTC()) + `, ` + arg(f.After.ID) + `)`
	}
	query += ` ORDER BY spent_at_utc DESC, id DESC`
	if f.Limit > 0 {
		query += ` LIMIT ` + arg(f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list transactions: %w", err)
	}
	defer rows.Close()

	out := []transaction.Transaction{}
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DueTransaction is a planned transaction the server has to post, with its
// owner.
type DueTransaction struct {
	UserUID string
	transaction.Transaction
}

// ListDueAutoPost returns at most limit planned transactions with auto_post
// and spent_at at or before now, of all active users, oldest first. A disabled
// user's stay planned until the account is active again. after continues from
// the cursor returned before; next is nil after the last batch.
func (s *Store) ListDueAutoPost(ctx context.Context, now time.Time, after *ListCursor, limit int) (due []DueTransaction, next *ListCursor, err error) {
	// auto_post is set on planned rows only, and names the partial index.
	query := `SELECT user_uid, ` + selectCols + ` FROM transactions
		WHERE auto_post AND spent_at_utc <= $1
		AND EXISTS (SELECT 1 FROM users u WHERE u.uid = transactions.user_uid AND u.status = $2)`
	args := []any{now.UTC(), string(user.StatusActive)}
	if after != nil {
		query += ` AND (spent_at_utc, id) > ($3, $4)`
		args = append(args, time.Unix(after.SpentAtUnix, 0).UTC(), after.ID)
	}
	query += ` ORDER BY spent_at_utc, id LIMIT ` + strconv.Itoa(limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("list due transactions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var d DueTransaction
		if d.Transaction, err = scan(leadingScanner{rows, &d.UserUID}); err != nil {
			return nil, nil, err
		}
		due = append(due, d)
	}
	if len(due) == limit {
		c := cursorOf(due[limit-1].Transaction)
		next = &c
	}
	return due, next, rows.Err()
}

// leadingScanner scans one column selected before those its caller knows.
type leadingScanner struct {
	r     scanner
	first any
}

func (l leadingScanner) Scan(dest ...any) error {
	return l.r.Scan(append([]any{l.first}, dest...)...)
}

// MaxSearchTerms is the most words a search may have.
const MaxSearchTerms = 10

// SearchTerms splits a search string into its words (separated by
// whitespace). Every word must match for a transaction to be found.
func SearchTerms(q string) []string {
	return strings.Fields(q)
}

// likeEscaper escapes the LIKE wildcards (and the escape character itself)
// so a search word matches literally.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

var groupedSearchNumber = regexp.MustCompile(`^-?[0-9]{1,3}(,[0-9]{3})+(\.[0-9]*)?$`)

// searchNumber reports whether term is a plain decimal number and returns it
// without any thousands separators. Commas must group the whole part in threes.
func searchNumber(term string) (string, bool) {
	if strings.Contains(term, ",") && !groupedSearchNumber.MatchString(term) {
		return "", false
	}
	n := strings.ReplaceAll(term, ",", "")
	if n == "" || len(n) > 30 {
		return "", false
	}
	dot := false
	digits := 0
	for i, r := range n {
		if r >= '0' && r <= '9' {
			digits++
		} else if r == '.' && !dot {
			dot = true
		} else if r != '-' || i != 0 { // only a leading minus sign is allowed
			return "", false
		}
	}
	return n, digits > 0
}

// searchCond is the SQL condition for one search word (case-insensitive
// substring match): the note, the balance names (the snapshot on the row and
// the balance's current name, source or destination), the category name, the
// import reference, the type (e.g. "asset sale") and the currency codes. A
// word that is a number also matches the amount, the amount received and the
// foreign currency amount exactly (120 finds 120.00). The notes, category
// names and amounts of splits match too. Placeholders are added
// with arg; $1 is the user uid.
func searchCond(term string, arg func(any) string) string {
	p := arg("%" + likeEscaper.Replace(term) + "%")
	like := func(col string) string { return col + ` ILIKE ` + p + ` ESCAPE '\'` }
	conds := []string{
		like(`note`),
		like(`account`),
		like(`to_account`),
		like(`import_ref`),
		like(`replace(type, '_', ' ')`),
		like(`currency`),
		like(`to_currency`),
		like(`foreign_currency`),
		// Two uncorrelated subqueries, so each runs once per search and not
		// once per transaction.
		`balance_uid IN (SELECT b.uid FROM balances b WHERE b.user_uid = $1 AND ` + like(`b.name`) + `)`,
		`to_balance_uid IN (SELECT b.uid FROM balances b WHERE b.user_uid = $1 AND ` + like(`b.name`) + `)`,
		`category_uid::text IN (SELECT c->>'uid' FROM user_categories uc CROSS JOIN LATERAL jsonb_array_elements(uc.categories) c WHERE uc.user_uid = $1 AND ` + like(`c->>'name'`) + `)`,
		// Splits: their notes and the names of their categories. The NULL
		// check lets Postgres skip the subquery for rows that are not split.
		`splits IS NOT NULL AND EXISTS (SELECT 1 FROM jsonb_array_elements(transactions.splits) sp WHERE ` + like(`sp->>'note'`) + `
			OR sp->>'category_uid' IN (SELECT c->>'uid' FROM user_categories uc CROSS JOIN LATERAL jsonb_array_elements(uc.categories) c WHERE uc.user_uid = $1 AND ` + like(`c->>'name'`) + `))`,
	}
	if n, ok := searchNumber(term); ok {
		v := arg(n) + `::numeric`
		conds = append(conds,
			`amount_minor::numeric / power(10::numeric, amount_scale) = `+v,
			`to_amount_minor::numeric / power(10::numeric, to_amount_scale) = `+v,
			`foreign_amount_minor::numeric / power(10::numeric, foreign_amount_scale) = `+v,
			`splits IS NOT NULL AND EXISTS (SELECT 1 FROM jsonb_array_elements(transactions.splits) sp WHERE (sp->>'amount_minor')::numeric / power(10::numeric, amount_scale) = `+v+`)`,
		)
	}
	return `(` + strings.Join(conds, ` OR `) + `)`
}

// ListPage is List for one page of at most f.Limit rows (f.Limit must be >
// 0). next is the cursor for the following page (pass it as f.After), or nil
// when there are no more rows.
func (s *Store) ListPage(ctx context.Context, userUID string, f ListFilter) (items []transaction.Transaction, next *ListCursor, err error) {
	if f.Limit < 1 {
		return nil, nil, fmt.Errorf("list transactions: page limit %d", f.Limit)
	}
	page := f.Limit
	f.Limit++ // one extra row tells whether another page exists
	items, err = s.List(ctx, userUID, f)
	if err != nil {
		return nil, nil, err
	}
	if len(items) > page {
		items = items[:page]
		c := cursorOf(items[page-1])
		next = &c
	}
	return items, next, nil
}

// Get returns one row from transactions owned by userUID or ErrNotFound
// (including when the id belongs to another user).
func (s *Store) Get(ctx context.Context, userUID string, id int64) (transaction.Transaction, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+selectCols+` FROM transactions WHERE id = $1 AND user_uid = $2`, id, userUID)
	e, err := scan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return transaction.Transaction{}, ErrNotFound
	}
	return e, err
}

// GetByUID returns one row from transactions by its UUID for userUID or
// ErrNotFound (including when the uid belongs to another user).
func (s *Store) GetByUID(ctx context.Context, userUID string, uid common_type.UID) (transaction.Transaction, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+selectCols+` FROM transactions WHERE uid = $1 AND user_uid = $2`, uid, userUID)
	e, err := scan(row)
	if errors.Is(err, sql.ErrNoRows) || isInvalidText(err) { // not a UUID: no such transaction
		return transaction.Transaction{}, ErrNotFound
	}
	return e, err
}

// UpdateWith loads row id from transactions, passes it to fn and stores the
// transaction fn returns, all inside one database transaction (so a PUT's
// read-modify-write is atomic). fn receives the current row and returns the
// new, already validated values; an error from fn aborts the update and is
// returned unchanged. fn may be called more than once (see inTx). ID, UID and
// CreatedAt are preserved, UpdatedAt is set
// to now (UTC) and Version is incremented.
//
// If opts.Version > 0 and differs from the stored version, ErrVersionConflict
// is returned. The old balance effect is reversed and the new one applied in
// the same database transaction (amount, type and account changes all work),
// so posting a planned transaction applies its effect and planning a posted
// one takes it out (see setStatus; an empty Status keeps the stored one);
// a new balance that is missing or in another currency is a
// *validate.ValidationError. Returns ErrNotFound if the row does not exist.
func (s *Store) UpdateWith(ctx context.Context, userUID string, id int64, opts WriteOptions, fn func(cur transaction.Transaction) (transaction.Transaction, error)) (transaction.Transaction, error) {
	var saved transaction.Transaction
	err := s.inTx(ctx, "update transaction", func(tx *sql.Tx) error {
		// The balances are locked before the transaction row (see inTx), so
		// read the row without a lock first to learn which balances these
		// are, then lock it and check that it is still the same.
		cur, err := transactionTx(ctx, tx, userUID, id, false)
		if err != nil {
			return err
		}
		if opts.Version > 0 && cur.Version != opts.Version {
			return ErrVersionConflict
		}
		next, err := fn(cur)
		if err != nil {
			return err
		}
		if _, err := lockBalances(ctx, tx, userUID, &cur, &next); err != nil {
			return err
		}
		locked, err := transactionTx(ctx, tx, userUID, id, true)
		if err != nil {
			return err
		}
		if locked.Version != cur.Version {
			return errStaleRead
		}
		// A server-recorded transaction (balance adjustment, beginning
		// balance) keeps its type, and nothing else becomes one.
		if (cur.Type.ServerRecorded() || next.Type.ServerRecorded()) && cur.Type != next.Type {
			return ErrReadOnly
		}
		if !next.Type.HasDirection() {
			next.AdjustmentDirection = nil
		} else if next.AdjustmentDirection == nil {
			return fmt.Errorf("%s without adjustment_direction", next.Type)
		}
		if next.Type == transaction.BeginningBalance {
			// It stays with its balance and comes before its other transactions.
			if next.BalanceUID != cur.BalanceUID {
				return validate.NewFieldError("balance_uid", transaction.ErrBeginningBalanceMove)
			}
			if err := checkBeginningBalanceDate(ctx, tx, userUID, id, next); err != nil {
				return err
			}
		}
		if err := checkFX(next); err != nil {
			return err
		}
		if err := checkForeign(next); err != nil {
			return err
		}
		if err := checkCharges(next); err != nil {
			return err
		}
		if err := checkSaleResult(next); err != nil {
			return err
		}
		if err := checkSplits(next); err != nil {
			return err
		}
		if err := checkWriteScales(next); err != nil {
			return err
		}
		scale, ok := money.MinorUnits(next.Currency)
		if !ok {
			return fmt.Errorf("unknown currency %q", next.Currency)
		}
		now := s.nowRFC3339()
		next.ID, next.UID, next.CreatedAt, next.UpdatedAt = cur.ID, cur.UID, cur.CreatedAt, &now
		next.Version = cur.Version + 1
		if err := setStatus(&next, &cur); err != nil {
			return err
		}
		next.Scale, next.ToScale = scale, toScale(next)

		var n int64
		err = writeChecked(ctx, tx, next, "update transaction", func() error {
			res, err := tx.ExecContext(ctx,
				`UPDATE transactions SET type = $1, amount_minor = $2, amount_scale = $3, currency = $4, balance_uid = $5, account = $6, to_balance_uid = $7, to_account = $8, category_uid = $9,
			        spent_at = $10, spent_at_utc = $11, note = $12, updated_at = $13, version = $14,
			        to_amount_minor = $15, to_amount_scale = $16, to_currency = $17, exchange_rate = $18, rate_source = $19, rate_date = $20, import_ref = $21,
			        foreign_amount_minor = $22, foreign_amount_scale = $23, foreign_currency = $24,
			        interest_amount_minor = $25, fee_amount_minor = $26, adjustment_direction = $27,
			        gain_loss_minor = $28, entire_asset_sale = $29, splits = $30, close_account = $31,
			        status = $32, auto_post = $33, balance_applied = $34
			 WHERE id = $35 AND version = $36`,
				append(append(append(append([]any{string(next.Type), next.AmountMinor, scale, next.Currency, next.BalanceUID, next.Account, next.ToBalanceUID, next.ToAccount, next.CategoryUID,
					next.SpentAt, spentUTC(next), next.Note, now, next.Version}, fxArgs(next)...), next.ImportRef), foreignArgs(next)...), next.InterestAmountMinor, next.FeeAmountMinor, directionArg(next),
					next.GainLossMinor, next.EntireAssetSale, splitsArg(next), next.CloseAccount,
					string(next.Status), next.AutoPost, next.AdjustsBalances, id, cur.Version)...)
			if err != nil {
				return err
			}
			n, err = res.RowsAffected()
			return err
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrVersionConflict
		}
		if err := applyBalanceEffects(ctx, tx, userUID, &cur, &next, now); err != nil {
			return err
		}
		if err := applyPostedSideEffects(ctx, tx, userUID, next, now); err != nil {
			return err
		}
		saved = next
		return nil
	})
	if err != nil {
		return transaction.Transaction{}, err
	}
	return saved, nil
}

// DeleteWith removes one row from transactions owned by userUID and reverses
// its balance effect, in one database transaction. Returns ErrNotFound
// (including when the id belongs to another user), ErrVersionConflict when
// opts.Version > 0 and differs from the stored one, or ErrUndeletable for a
// beginning balance.
func (s *Store) DeleteWith(ctx context.Context, userUID string, id int64, opts WriteOptions) error {
	return s.inTx(ctx, "delete transaction", func(tx *sql.Tx) error {
		// Balances first, then the row, as in UpdateWith.
		seen, err := transactionTx(ctx, tx, userUID, id, false)
		if err != nil {
			return err
		}
		if _, err := lockBalances(ctx, tx, userUID, &seen); err != nil {
			return err
		}
		cur, err := transactionTx(ctx, tx, userUID, id, true)
		if err != nil {
			return err
		}
		if opts.Version > 0 && cur.Version != opts.Version {
			return ErrVersionConflict
		}
		if !slices.Equal(balanceRefs(cur), balanceRefs(seen)) {
			return errStaleRead
		}
		if cur.Type == transaction.BeginningBalance {
			return ErrUndeletable
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE id = $1`, id); err != nil {
			return fmt.Errorf("delete transaction: %w", err)
		}
		if err := applyBalanceEffects(ctx, tx, userUID, &cur, nil, s.nowRFC3339()); err != nil {
			return err
		}
		return nil
	})
}

// transactionTx returns userUID's transaction id inside tx, or ErrNotFound.
// With lock the row is locked FOR UPDATE; take the locks on its balances
// first (see inTx).
func transactionTx(ctx context.Context, tx *sql.Tx, userUID string, id int64, lock bool) (transaction.Transaction, error) {
	query := `SELECT ` + selectCols + ` FROM transactions WHERE id = $1 AND user_uid = $2`
	if lock {
		query += ` FOR UPDATE`
	}
	e, err := scan(tx.QueryRowContext(ctx, query, id, userUID))
	if errors.Is(err, sql.ErrNoRows) {
		return transaction.Transaction{}, ErrNotFound
	}
	return e, err
}

// directionArg is the adjustment_direction column value (NULL unless next is
// a balance adjustment or beginning balance).
func directionArg(next transaction.Transaction) any {
	if next.AdjustmentDirection == nil {
		return nil
	}
	return string(*next.AdjustmentDirection)
}

// checkFX enforces the cross-currency invariants: the to_* fields are set
// together, only on a transfer, and only when to_currency differs.
func checkFX(e transaction.Transaction) error {
	if e.ToCurrency == nil && e.ToAmountMinor == nil {
		if e.ExchangeRate != nil || e.RateSource != nil || e.RateDate != nil {
			return errors.New("exchange_rate/rate_source/rate_date set without to_amount")
		}
		return nil
	}
	if e.Type != transaction.Transfer || e.ToCurrency == nil || e.ToAmountMinor == nil || *e.ToAmountMinor <= 0 ||
		e.ExchangeRate == nil || e.RateSource == nil || *e.ToCurrency == e.Currency {
		return fmt.Errorf("invalid cross-currency fields on a %s transaction", e.Type)
	}
	if _, ok := money.MinorUnits(*e.ToCurrency); !ok {
		return fmt.Errorf("unknown currency %q", *e.ToCurrency)
	}
	return nil
}

// toScale is the scale to_amount_minor is written with: that of to_currency,
// or 0 when there is none.
func toScale(e transaction.Transaction) int {
	if e.ToCurrency == nil {
		return 0
	}
	scale, _ := money.MinorUnits(*e.ToCurrency)
	return scale
}

// fxArgs are the values of the to_amount_minor ... rate_date columns.
func fxArgs(e transaction.Transaction) []any {
	if e.ToCurrency == nil {
		return []any{nil, nil, nil, nil, nil, nil}
	}
	return []any{*e.ToAmountMinor, toScale(e), *e.ToCurrency, *e.ExchangeRate, *e.RateSource, e.RateDate}
}

// checkForeign enforces the foreign-amount invariants: the fields are set
// together, only on a type that allows them, in a known currency other than
// the transaction currency, with a positive amount.
func checkForeign(e transaction.Transaction) error {
	if e.ForeignCurrency == nil && e.ForeignAmountMinor == nil && e.ForeignAmount == nil {
		return nil
	}
	if !e.Type.AllowsForeignAmount() || e.ForeignCurrency == nil || e.ForeignAmountMinor == nil || *e.ForeignAmountMinor <= 0 ||
		*e.ForeignCurrency == e.Currency {
		return fmt.Errorf("invalid foreign amount fields on a %s transaction", e.Type)
	}
	if _, ok := money.MinorUnits(*e.ForeignCurrency); !ok {
		return fmt.Errorf("unknown currency %q", *e.ForeignCurrency)
	}
	return nil
}

// foreignArgs are the values of the foreign_amount_minor, foreign_amount_scale
// and foreign_currency columns.
func foreignArgs(e transaction.Transaction) []any {
	if e.ForeignCurrency == nil {
		return []any{nil, nil, nil}
	}
	scale, _ := money.MinorUnits(*e.ForeignCurrency)
	return []any{*e.ForeignAmountMinor, scale, *e.ForeignCurrency}
}

// checkCharges enforces the debt-charge invariants: interest and fees are
// positive when set, interest, fees and close_account only on a repay_debt,
// and a repay_debt has a category only when it has charges.
func checkCharges(e transaction.Transaction) error {
	if e.CloseAccount && !e.Type.AllowsCharges() {
		return fmt.Errorf("close_account on a %s transaction", e.Type)
	}
	for _, m := range []*int64{e.InterestAmountMinor, e.FeeAmountMinor} {
		if m != nil && (*m <= 0 || !e.Type.AllowsCharges()) {
			return fmt.Errorf("invalid interest/fee fields on a %s transaction", e.Type)
		}
	}
	if e.Type == transaction.RepayDebt && e.CategoryUID != nil && e.ChargesMinor() == 0 {
		return errors.New("repay_debt category without interest or fees")
	}
	return nil
}

// checkSaleResult enforces the asset-sale invariants: gain_loss and
// entire_asset_sale only on an asset_sale, gain_loss non-zero when set and
// never a loss larger than the principal, a principal of 0 only with a gain
// (issue #257), and a category on an asset_sale only when it has a gain or
// loss.
func checkSaleResult(e transaction.Transaction) error {
	if !e.Type.AllowsSaleResult() {
		if e.GainLossMinor != nil || e.EntireAssetSale {
			return fmt.Errorf("invalid asset sale fields on a %s transaction", e.Type)
		}
		return nil
	}
	if g := e.GainLossMinor; g != nil && (*g == 0 || e.AmountMinor+*g < 0) {
		return errors.New("invalid gain_loss on an asset_sale")
	}
	if e.AmountMinor == 0 && e.GainLossValue() <= 0 {
		return errors.New("asset_sale with a principal of 0 needs a gain")
	}
	if e.CategoryUID != nil && e.GainLossValue() == 0 {
		return errors.New("asset_sale category without a gain or loss")
	}
	return nil
}

// hideClosedBalance hides the destination balance of e (to_balance_uid)
// when e closes it: an entire asset sale (the asset sold) or a repay_debt
// with close_account (the card or loan repaid). Only a balance not hidden
// yet changes (version +1). The balance is never shown again automatically.
func hideClosedBalance(ctx context.Context, tx *sql.Tx, userUID string, e transaction.Transaction, now string) error {
	closes := (e.Type == transaction.AssetSale && e.EntireAssetSale) || (e.Type == transaction.RepayDebt && e.CloseAccount)
	if !closes || e.ToBalanceUID == nil {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE balances SET hidden = true, updated_at = $1, version = version + 1 WHERE user_uid = $2 AND uid = $3 AND NOT hidden`,
		now, userUID, *e.ToBalanceUID); err != nil {
		return fmt.Errorf("hide closed balance: %w", err)
	}
	return nil
}

// spentUTC is the spent_at_utc value of e: its spend time at second
// precision (spent_at is stored at second precision too), in UTC.
func spentUTC(e transaction.Transaction) time.Time {
	return e.SpentTime.Truncate(time.Second).UTC()
}

func scan(r scanner) (transaction.Transaction, error) {
	var e transaction.Transaction
	var scale int
	var created time.Time
	var updated, rateDate sql.NullTime
	var toUID, toName, catUID, dir sql.NullString
	var typ string
	var toMinor, toScale sql.NullInt64
	var toCur, rate, rateSrc, importRef sql.NullString
	var fMinor, fScale sql.NullInt64
	var fCur sql.NullString
	var interest, fee, gainLoss sql.NullInt64
	var splits []byte
	if err := r.Scan(&e.ID, &e.UID, &typ, &e.AmountMinor, &scale, &e.Currency, &e.BalanceUID, &e.Account, &toUID, &toName, &catUID, &e.SpentAt, &e.Note, &created, &updated,
		&e.Version, &e.AdjustsBalances, &dir, &toMinor, &toScale, &toCur, &rate, &rateSrc, &rateDate, &importRef,
		&fMinor, &fScale, &fCur, &interest, &fee, &gainLoss, &e.EntireAssetSale, &splits, &e.CloseAccount, &e.Status, &e.AutoPost); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return e, err
		}
		return e, fmt.Errorf("scan transaction: %w", err)
	}
	// Every amount in the transaction currency is at amount_scale: convert
	// them together.
	var stored []storedSplit
	if splits != nil {
		if err := json.Unmarshal(splits, &stored); err != nil {
			return e, fmt.Errorf("scan transaction splits: %w", err)
		}
	}
	amounts := []*int64{&e.AmountMinor, &interest.Int64, &fee.Int64, &gainLoss.Int64} // NULL is 0
	for i := range stored {
		amounts = append(amounts, &stored[i].AmountMinor)
	}
	scale = currentScale(e.Currency, scale, amounts...)
	e.Scale = scale
	e.Amount = money.FormatAmount(e.AmountMinor, scale)
	e.CreatedAt, e.UpdatedAt = ts(created), nullTS(updated)
	e.Type = transaction.Type(typ)
	if toUID.Valid {
		to := transaction.UID(toUID.String)
		e.ToBalanceUID = &to
	}
	if toName.Valid {
		e.ToAccount = &toName.String
	}
	if catUID.Valid {
		cat := transaction.UID(catUID.String)
		e.CategoryUID = &cat
	}
	if dir.Valid {
		d := transaction.Direction(dir.String)
		e.AdjustmentDirection = &d
	}
	if toMinor.Valid && toCur.Valid {
		m, c := toMinor.Int64, toCur.String
		e.ToScale = currentScale(c, int(toScale.Int64), &m)
		a := money.FormatAmount(m, e.ToScale)
		e.ToAmountMinor, e.ToAmount, e.ToCurrency = &m, &a, &c
		if rate.Valid {
			e.ExchangeRate = &rate.String
		}
		if rateSrc.Valid {
			e.RateSource = &rateSrc.String
		}
		if rateDate.Valid {
			d := dateOnly(rateDate.Time)
			e.RateDate = &d
		}
	}
	if importRef.Valid {
		e.ImportRef = &importRef.String
	}
	if fMinor.Valid && fCur.Valid {
		m, c := fMinor.Int64, fCur.String
		a := money.FormatAmount(m, currentScale(c, int(fScale.Int64), &m))
		e.ForeignAmountMinor, e.ForeignAmount, e.ForeignCurrency = &m, &a, &c
	}
	// Interest and fees are in the transaction currency, at amount_scale.
	if interest.Valid {
		m, a := interest.Int64, money.FormatAmount(interest.Int64, scale)
		e.InterestAmountMinor, e.InterestAmount = &m, &a
	}
	if fee.Valid {
		m, a := fee.Int64, money.FormatAmount(fee.Int64, scale)
		e.FeeAmountMinor, e.FeeAmount = &m, &a
	}
	if gainLoss.Valid {
		m, a := gainLoss.Int64, money.FormatAmount(gainLoss.Int64, scale)
		e.GainLossMinor, e.GainLoss = &m, &a
	}
	if splits != nil {
		e.Splits = make([]transaction.Split, len(stored))
		for i, sp := range stored {
			e.Splits[i] = transaction.Split{
				Amount: money.FormatAmount(sp.AmountMinor, scale), AmountMinor: sp.AmountMinor,
				CategoryUID: sp.CategoryUID, Note: sp.Note,
			}
		}
	}
	if t, err := time.Parse(time.RFC3339, e.SpentAt); err == nil {
		e.SpentTime = t
	}
	return e, nil
}

// storedSplit is one element of the transactions.splits jsonb array: a
// split's amount in minor units at the row's amount_scale, its category and
// note.
type storedSplit struct {
	AmountMinor int64           `json:"amount_minor"`
	CategoryUID common_type.UID `json:"category_uid"`
	Note        string          `json:"note"`
}

// splitsArg is the splits column value of e: NULL when it is not split,
// else the JSON text of its splits.
func splitsArg(e transaction.Transaction) any {
	if len(e.Splits) == 0 {
		return nil
	}
	stored := make([]storedSplit, len(e.Splits))
	for i, sp := range e.Splits {
		stored[i] = storedSplit{AmountMinor: sp.AmountMinor, CategoryUID: sp.CategoryUID, Note: sp.Note}
	}
	b, _ := json.Marshal(stored) // plain ints and strings: cannot fail
	return string(b)
}

// splitCategoryJSON is the jsonb value that a splits column containing a
// split of category uid contains (for the @> operator).
func splitCategoryJSON(uid common_type.UID) string {
	b, _ := json.Marshal([]map[string]string{{"category_uid": string(uid)}})
	return string(b)
}

// categoryCond is the SQL condition "the transaction is in the category":
// its category_uid is uidP, or one of its splits has that category
// (splitsP is splitCategoryJSON of the uid). Both are placeholders.
func categoryCond(uidP, splitsP string) string {
	return `(category_uid = ` + uidP + ` OR splits @> ` + splitsP + `::jsonb)`
}

// checkSplits enforces the split invariants: only an expense or income may
// be split, into MinSplits..MaxSplits positive amounts with a category each,
// whose sum is the amount; a split transaction has no category of its own.
func checkSplits(e transaction.Transaction) error {
	if len(e.Splits) == 0 {
		return nil
	}
	if !e.Type.AllowsSplits() || e.CategoryUID != nil || len(e.Splits) < transaction.MinSplits || len(e.Splits) > transaction.MaxSplits {
		return fmt.Errorf("invalid splits on a %s transaction", e.Type)
	}
	var sum int64
	for _, sp := range e.Splits {
		if sp.AmountMinor <= 0 || sp.AmountMinor > e.AmountMinor-sum || !sp.CategoryUID.Valid() {
			return errors.New("invalid split amount or category")
		}
		sum += sp.AmountMinor
	}
	if sum != e.AmountMinor {
		return errors.New("split amounts do not add up to the amount")
	}
	return nil
}
