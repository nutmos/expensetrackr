package transaction

import (
	"fmt"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// RateSourceManual is the rate_source of a to_amount the client gave.
const RateSourceManual = "manual"

// RateFunc looks up an exchange rate: Quote.Rate units of to per 1 from, for
// date (YYYY-MM-DD) as seen in loc. The API passes a Frankfurter lookup
// (cached, memoized per bulk request); tests pass a stub.
type RateFunc func(from, to, date string, loc *time.Location) (fx.Quote, error)

// ConvertTransfer fills the cross-currency fields of a transfer e whose
// balances src and dst have been resolved (see docs/exchange-rates.md):
//
//   - not a transfer, or no destination: the fields are cleared;
//   - to_currency, if sent, must be dst's currency, and src must be in the
//     transaction currency (checked before any rate lookup);
//   - same currency: to_amount, if sent, must equal amount; nothing is stored;
//   - to_amount sent: a manual rate (to_amount / amount);
//   - PUT (prev set) with nothing that affects the conversion changed and no
//     to_amount: the stored conversion is kept (rates are never refetched);
//   - a planned prev: its market rate is only an estimate, so sending its
//     to_amount back counts as no to_amount;
//   - posting a planned prev (e.Status, see ResolveStatus) with no to_amount:
//     a market rate is looked up again, a manual to_amount is kept, also when
//     the date moved;
//   - otherwise rate is called for the spent_at date and the amount
//     converted, rounded half up to dst's minor units.
//
// in carries the client's to_amount / to_currency. Errors are a
// *ValidationError, or rate's error unchanged (fx.ErrUnavailable, ...).
func (e *Transaction) ConvertTransfer(in CreateInput, src, dst balance.Balance, prev *Transaction, rate RateFunc) error {
	e.ToAmount, e.ToAmountMinor, e.ToCurrency, e.ExchangeRate, e.RateSource, e.RateDate = nil, nil, nil, nil, nil, nil
	if e.Type != Transfer || dst.UID == "" {
		return nil
	}
	rawTo := strings.TrimSpace(string(in.ToAmount))
	if tc := money.NormalizeCode(in.ToCurrency); tc != "" && tc != dst.Currency {
		return validate.NewFieldError(FieldToCurrency, fmt.Sprintf("must be %s, the currency of the destination balance %q", dst.Currency, dst.Name))
	}
	if src.Currency != e.Currency {
		// Same message the store gives; checked first so no rate is fetched.
		return validate.NewFieldError(FieldBalanceUID, fmt.Sprintf(
			"balance %q is in %s but the transaction is in %s; the currencies must match", src.Name, src.Currency, e.Currency))
	}
	toScale, _ := money.MinorUnits(dst.Currency)
	fromScale, _ := money.MinorUnits(e.Currency)
	if dst.Currency == e.Currency {
		if rawTo != "" {
			m, err := money.ParseAmount(rawTo, toScale)
			if err != nil {
				return validate.NewFieldError(FieldToAmount, err.Error())
			}
			if m != e.AmountMinor {
				return validate.NewFieldError(FieldToAmount, "must equal amount (or be omitted) when both balances use the same currency")
			}
		}
		return nil
	}
	cur := dst.Currency
	e.ToCurrency = &cur
	// The stored conversion can be reused only for the same money, and only
	// if it is at to_currency's current number of decimals (the store
	// converts it on read when it can).
	reusable := e.sameConversion(prev) && prev.ToAmount != nil && *prev.ToAmount == money.FormatAmount(*prev.ToAmountMinor, toScale)
	wasPlanned := prev != nil && prev.Status == Planned
	estimate := wasPlanned && reusable && prev.RateSource != nil && *prev.RateSource != RateSourceManual
	if estimate && rawTo != "" {
		if m, err := money.ParseAmount(rawTo, toScale); err == nil && m == *prev.ToAmountMinor {
			rawTo = ""
		}
	}
	if rawTo != "" {
		m, err := money.ParseAmount(rawTo, toScale)
		if err != nil {
			return validate.NewFieldError(FieldToAmount, err.Error())
		}
		amt, r, source := money.FormatAmount(m, toScale), fx.ManualRate(e.AmountMinor, fromScale, m, toScale), RateSourceManual
		e.ToAmountMinor, e.ToAmount, e.ExchangeRate, e.RateSource = &m, &amt, &r, &source
		return nil
	}
	keep := reusable && LocalDate(prev.SpentAt) == LocalDate(e.SpentAt)
	if wasPlanned && e.Status == Posted {
		keep = reusable && !estimate
	}
	if keep {
		e.ToAmountMinor, e.ToAmount, e.ExchangeRate, e.RateSource, e.RateDate = prev.ToAmountMinor, prev.ToAmount, prev.ExchangeRate, prev.RateSource, prev.RateDate
		return nil
	}
	q, err := rate(e.Currency, cur, LocalDate(e.SpentAt), e.SpentTime.Location())
	if err != nil {
		return err
	}
	m, err := fx.Convert(e.AmountMinor, fromScale, q.Rate, toScale)
	if err != nil {
		return validate.NewFieldError(FieldAmount, err.Error())
	}
	amt, r, source, date := money.FormatAmount(m, toScale), q.Rate, q.Source, q.Date
	e.ToAmountMinor, e.ToAmount, e.ExchangeRate, e.RateSource, e.RateDate = &m, &amt, &r, &source, &date
	return nil
}

// sameConversion reports whether prev (the stored transaction on PUT) has a
// conversion into e.ToCurrency of the same money: type, currency, amount and
// both balances are unchanged. The spent_at date may differ.
func (e *Transaction) sameConversion(prev *Transaction) bool {
	return prev != nil && prev.ToCurrency != nil && prev.ToAmountMinor != nil && *prev.ToCurrency == *e.ToCurrency &&
		prev.Type == e.Type && prev.Currency == e.Currency && prev.AmountMinor == e.AmountMinor &&
		prev.BalanceUID == e.BalanceUID && prev.ToBalanceUID != nil && e.ToBalanceUID != nil && *prev.ToBalanceUID == *e.ToBalanceUID
}

// LocalDate is the YYYY-MM-DD part of an RFC 3339 spent_at, i.e. the date in
// the offset the user entered.
func LocalDate(spentAt string) string {
	if len(spentAt) >= 10 {
		return spentAt[:10]
	}
	return spentAt
}
