package store

import (
	"context"
	"database/sql"
	"fmt"
	"math/big"
	"strconv"
	"time"

	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/report"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// SumFlows aggregates userUID's expense, income and return-on-investment
// transactions with the given status spent in [from, to] (either bound may be nil) by type,
// currency, category, stored scale and day (the date part of spent_at, in
// the offset it was entered with), for the income & expense report. The
// interest and fees of debt repayments are included as expense rows (under
// the repayment's category, if any); their principal is not. The gain of an
// asset sale is included as an income row and its loss as an expense row
// (under the sale's category, if any); its principal is not. A split
// transaction is counted once per split, under the split's category.
// Sums are computed by Postgres as numeric, so they never overflow.
func (s *Store) SumFlows(ctx context.Context, userUID string, status StatusFilter, from, to *time.Time) ([]report.FlowRow, error) {
	args := []any{userUID}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	types := make([]string, len(report.FlowTypes))
	for i, t := range report.FlowTypes {
		types[i] = string(t)
	}
	// A split transaction contributes one row per split (sp), under the
	// split's category; any other transaction one row (sp is NULL). The
	// last column counts each transaction once (at its first split).
	query := `SELECT CASE WHEN type = 'repay_debt' THEN 'expense'
			WHEN type = 'asset_sale' THEN CASE WHEN gain_loss_minor > 0 THEN 'income' ELSE 'expense' END
			ELSE type END AS flow_type, currency,
		coalesce((sp.value->>'category_uid')::uuid, category_uid) AS flow_category, amount_scale,
		SUM(CASE WHEN type = 'repay_debt' THEN coalesce(interest_amount_minor, 0) + coalesce(fee_amount_minor, 0)
			WHEN type = 'asset_sale' THEN abs(gain_loss_minor)
			WHEN sp.value IS NOT NULL THEN (sp.value->>'amount_minor')::numeric
			ELSE amount_minor END)::text, COUNT(*), COUNT(*) FILTER (WHERE sp.n IS NULL OR sp.n = 1),
		left(spent_at, 10) AS flow_day
		FROM transactions LEFT JOIN LATERAL jsonb_array_elements(splits) WITH ORDINALITY sp(value, n) ON true
		WHERE user_uid = $1
		AND (type = ANY(` + arg(types) + `) OR (type = 'repay_debt' AND (interest_amount_minor IS NOT NULL OR fee_amount_minor IS NOT NULL))
			OR (type = 'asset_sale' AND gain_loss_minor IS NOT NULL))` + status.cond()
	if from != nil {
		query += ` AND spent_at_utc >= ` + arg(from.UTC())
	}
	if to != nil {
		query += ` AND spent_at_utc <= ` + arg(to.UTC())
	}
	query += ` GROUP BY flow_type, currency, flow_category, amount_scale, flow_day`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sum flows: %w", err)
	}
	defer rows.Close()
	out := []report.FlowRow{}
	for rows.Next() {
		var (
			r        report.FlowRow
			typ, sum string
			cat      sql.NullString
		)
		if err := rows.Scan(&typ, &r.Currency, &cat, &r.Scale, &sum, &r.Count, &r.TxCount, &r.Day); err != nil {
			return nil, fmt.Errorf("scan flow: %w", err)
		}
		r.Type = transaction.Type(typ)
		if cat.Valid {
			uid := common_type.UID(cat.String)
			r.CategoryUID = &uid
		}
		v, ok := new(big.Int).SetString(sum, 10)
		if !ok {
			return nil, fmt.Errorf("scan flow: bad sum %q", sum)
		}
		r.SumMinor = v
		out = append(out, r)
	}
	return out, rows.Err()
}

// SumInvestmentFlows aggregates userUID's posted transactions on assets (uids
// of other_asset balances; others give no rows) for the investment summary:
// see report.InvestmentRow for what each group holds. The rows are ordered by
// their group keys. Sums are computed by Postgres as numeric, so they never
// overflow.
func (s *Store) SumInvestmentFlows(ctx context.Context, userUID string, assets []common_type.UID) ([]report.InvestmentRow, error) {
	out := []report.InvestmentRow{}
	if len(assets) == 0 {
		return out, nil
	}
	uids := make([]string, len(assets))
	for i, a := range assets {
		uids[i] = string(a)
	}
	rows, err := s.db.QueryContext(ctx, sumInvestmentFlowsQuery, userUID, uids)
	if err != nil {
		return nil, fmt.Errorf("sum investment flows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			r                    report.InvestmentRow
			asset, typ, sum, win string
			other                sql.NullString
		)
		if err := rows.Scan(&asset, &typ, &r.Out, &other, &r.Currency, &r.Day, &r.Scale,
			&sum, &win, &r.Last.SpentAtUnix, &r.Last.ID, &r.EntireSale.SpentAtUnix, &r.EntireSale.ID, &r.Count); err != nil {
			return nil, fmt.Errorf("scan investment flow: %w", err)
		}
		r.AssetUID, r.Type, r.OtherUID = common_type.UID(asset), transaction.Type(typ), common_type.UID(other.String)
		var ok bool
		if r.SumMinor, ok = new(big.Int).SetString(sum, 10); !ok {
			return nil, fmt.Errorf("scan investment flow: bad sum %q", sum)
		}
		if r.Type == transaction.AssetSale {
			if r.GainMinor, ok = new(big.Int).SetString(win, 10); !ok {
				return nil, fmt.Errorf("scan investment flow: bad gain %q", win)
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// sumInvestmentFlowsQuery takes the user's uid and the asset uids. An asset
// is the balance_uid of some types and the to_balance_uid of others (a
// transfer can be either), so each side is read by its own index; a transfer
// between two of the assets is in both. An asset's part in any other type is
// not counted.
// The assets are narrowed to the user's other_asset balances in each side's
// index condition: as a filter on the union, Postgres read both sides again
// for every asset.
const sumInvestmentFlowsQuery = `SELECT asset, type, is_out, other, currency, day, scale,
		SUM(amount)::text, SUM(gain)::text, (max(pos))[1], (max(pos))[2],
		coalesce((max(pos) FILTER (WHERE entire))[1], 0), coalesce((max(pos) FILTER (WHERE entire))[2], 0), COUNT(*)
	FROM (
		SELECT balance_uid AS asset, type, type = 'transfer' AS is_out,
			CASE WHEN type = 'transfer' THEN to_balance_uid END AS other,
			currency, '' AS day, amount_scale AS scale,
			CASE WHEN adjustment_direction = 'decrease' THEN -amount_minor ELSE amount_minor END AS amount,
			0::bigint AS gain, false AS entire,
			ARRAY[extract(epoch FROM spent_at_utc)::bigint, id] AS pos
		FROM transactions
		WHERE user_uid = $1 AND status = 'posted' AND balance_uid = ANY(ARRAY(` + investmentAssets + `))
			AND type IN ('beginning_balance', 'balance_adjustment', 'transfer', 'income')
		UNION ALL
		SELECT to_balance_uid, type, false,
			CASE WHEN type = 'transfer' THEN balance_uid END,
			CASE WHEN type = 'transfer' THEN coalesce(to_currency, currency) ELSE currency END,
			CASE WHEN type = 'return_on_investment' THEN left(spent_at, 10) ELSE '' END,
			CASE WHEN type = 'transfer' THEN coalesce(to_amount_scale, amount_scale) ELSE amount_scale END,
			CASE WHEN type = 'transfer' THEN coalesce(to_amount_minor, amount_minor) ELSE amount_minor END,
			coalesce(gain_loss_minor, 0), entire_asset_sale,
			ARRAY[extract(epoch FROM spent_at_utc)::bigint, id]
		FROM transactions
		WHERE user_uid = $1 AND status = 'posted' AND to_balance_uid = ANY(ARRAY(` + investmentAssets + `))
			AND type IN ('asset_purchase', 'asset_sale', 'return_on_investment', 'transfer')
	) f
	GROUP BY asset, type, is_out, other, currency, day, scale
	ORDER BY asset, type, is_out, other, currency, day, scale`

// investmentAssets selects those of the uids $2 that are other_asset balances
// of the user $1.
const investmentAssets = `SELECT uid FROM balances WHERE user_uid = $1 AND type = 'other_asset' AND uid = ANY($2::uuid[])`
