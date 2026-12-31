// Types of the JSON API's responses, as the page uses them. The source of truth
// is pkg/apidoc/openapi.yaml (same names); update both together.

/** What any endpoint answers on an error; the fields of a 422 by input name. */
export interface ApiError {
  error: string;
  code: string;
  fields: Record<string, string>;
}

/**
 * A parsed response body: T, or an ApiError when `res.ok` is false. The
 * compiler can't tie the two to `res.ok`, so check that before using T.
 */
export type Reply<T> = T & Partial<ApiError>;

/** A 409 version_conflict also carries the record as it is now. */
export type VersionedReply<T> = Reply<T> & { current?: Partial<T> };

export type BalanceKind = "asset" | "liability";

export type APITokenScope = "read" | "write";

export interface APIToken {
  uid: string;
  name: string;
  prefix: string;
  scopes: APITokenScope[];
  created_at: string;
  last_used_at: string | null;
  expires_at: string | null;
}

export type APITokenCreated = APIToken & { token: string };

export interface APITokenList {
  tokens: APIToken[];
  count: number;
}

export interface CurrencyInfo {
  code: string;
  name: string;
  scale: number;
  flag: string;
}

export type TransactionType = "expense" | "income" | "transfer" | "asset_purchase" | "return_on_investment" | "asset_sale" | "repay_debt" | "balance_adjustment" | "beginning_balance";

export type TransactionWriteType = "expense" | "income" | "transfer" | "asset_purchase" | "return_on_investment" | "asset_sale" | "repay_debt";

export type AdjustmentDirection = "increase" | "decrease";

export interface Split {
  amount: string;
  amount_minor: number;
  category_uid: string;
  note: string;
}

export interface ConversionRate {
  from: string;
  to: string;
  rate: string;
}

export interface ExchangeRate {
  from: string;
  to: string;
  rate: string;
  date: string;
  source: "frankfurter" | "currency_api" | "same_currency";
}

export interface Transaction {
  uid: string;
  amount: string;
  amount_minor: number;
  currency: string;
  type: TransactionType;
  balance_uid: string;
  account: string;
  to_balance_uid: string | null;
  to_account: string | null;
  category_uid: string | null;
  spent_at: string;
  note: string;
  created_at: string;
  updated_at: string | null;
  version: number;
  status: "posted" | "planned";
  auto_post: boolean;
  adjusts_balances: boolean;
  adjustment_direction: "increase" | "decrease" | null;
  to_amount: string | null;
  to_amount_minor: number | null;
  to_currency: string | null;
  exchange_rate: string | null;
  rate_source: "frankfurter" | "currency_api" | "manual" | null;
  rate_date: string | null;
  import_ref: string | null;
  foreign_amount: string | null;
  foreign_amount_minor: number | null;
  foreign_currency: string | null;
  interest_amount: string | null;
  interest_amount_minor: number | null;
  fee_amount: string | null;
  fee_amount_minor: number | null;
  close_account: boolean;
  gain_loss: string | null;
  gain_loss_minor: number | null;
  entire_asset_sale: boolean;
  splits: Split[] | null;
  conversion_rates: ConversionRate[] | null;
}

export interface TransactionList {
  transactions: Transaction[];
  count: number;
  next_cursor: string | null;
}

export type BalanceType = "payment_account" | "credit_card" | "other_asset" | "other_liability";

export interface Balance {
  uid: string;
  name: string;
  type: BalanceType;
  kind: BalanceKind;
  currency: string;
  description: string;
  balance: string | null;
  balance_minor: number | null;
  debt: string | null;
  debt_minor: number | null;
  limit: string | null;
  limit_minor: number | null;
  available: string | null;
  available_minor: number | null;
  over_limit: boolean | null;
  hidden: boolean;
  created_at: string;
  updated_at: string | null;
  version: number;
}

export interface BalanceTotals {
  currency: string;
  assets: string;
  liabilities: string;
  net: string;
  credit_limit: string;
  available_credit: string;
}

export interface BalanceList {
  balances: Balance[];
  count: number;
  totals: BalanceTotals[];
}

export interface BalanceDeleted {
  deleted_transactions: number;
}

export type CategoryType = "expense" | "income";

export interface Category {
  uid: string;
  name: string;
  type: CategoryType;
  description: string;
  budget: string | null;
  budget_minor: number | null;
  budget_currency: string | null;
  created_at: string;
  updated_at: string | null;
}

export interface CategoryList {
  categories: Category[];
  count: number;
  default_budget_currency: string;
}

export interface ReportConversion {
  currency: string;
  method: "daily" | "latest";
  rates: ExchangeRate[];
  error: string | null;
}

export interface ReportCategoryAmount {
  category_uid: string | null;
  category_name: string | null;
  amount: string;
  amount_minor: string;
  count: number;
}

export interface ReportCurrencyFlow {
  currency: string;
  income: string;
  expense: string;
  net: string;
  income_count: number;
  expense_count: number;
  income_by_category: ReportCategoryAmount[];
  expense_by_category: ReportCategoryAmount[];
}

export interface IncomeExpenseReport {
  report: "income-expense";
  from: string | null;
  to: string | null;
  currencies: ReportCurrencyFlow[];
  combined: ReportCurrencyFlow | null;
  conversion: ReportConversion | null;
}

export interface ReportAccountAmount {
  uid: string;
  name: string;
  type: BalanceType;
  kind: BalanceKind;
  amount: string;
  amount_minor: number;
  original_currency: string | null;
  original_amount: string | null;
}

export interface ReportTypeAmount {
  type: BalanceType;
  kind: BalanceKind;
  amount: string;
  count: number;
}

export interface ReportCurrencyPosition {
  currency: string;
  assets: string;
  liabilities: string;
  net: string;
  by_type: ReportTypeAmount[];
  accounts: ReportAccountAmount[];
}

export interface AssetsLiabilitiesReport {
  report: "assets-liabilities";
  as_of: string;
  currencies: ReportCurrencyPosition[];
  combined: ReportCurrencyPosition | null;
  conversion: ReportConversion | null;
}

export interface ReportBalanceRef {
  uid: string;
  name: string;
  type: BalanceType;
  kind: BalanceKind;
  currency: string;
  hidden: boolean;
  amount: string;
}

export interface ReportBalanceEntry {
  uid: string;
  type: TransactionType;
  spent_at: string;
  category_uid: string | null;
  category_name: string | null;
  counterparty: string | null;
  note: string;
  amount: string;
  currency: string;
  money_in: string | null;
  money_out: string | null;
  amount_after: string;
}

export interface BalanceTransactionsReport {
  report: "balance-transactions";
  balance: ReportBalanceRef;
  from: string | null;
  to: string | null;
  opening_amount: string;
  closing_amount: string;
  money_in: string;
  money_out: string;
  net: string;
  count: number;
  transactions: ReportBalanceEntry[];
}

export interface ReportMovementPoint {
  date: string;
  end_date: string;
  amount: string;
  money_in: string;
  money_out: string;
  count: number;
}

export interface ReportMovementExtreme {
  amount: string;
  date: string;
}

export interface BalanceMovementReport {
  report: "balance-movement";
  balance: ReportBalanceRef;
  from: string;
  to: string;
  interval: "day" | "week" | "month";
  opening_amount: string;
  closing_amount: string;
  money_in: string;
  money_out: string;
  net: string;
  count: number;
  low: ReportMovementExtreme;
  high: ReportMovementExtreme;
  points: ReportMovementPoint[];
  converted: ReportMovementAmounts | null;
  conversion: ReportConversion;
  /** With ?projected=true only; null when the range ends before today. */
  projection?: ReportMovementProjection | null;
}

export interface ReportProjectedPoint {
  date: string;
  end_date: string;
  amount: string;
  count: number;
}

/** Recorded amounts from today on, plus the planned transactions (issue #409). */
export interface ReportMovementProjection {
  count: number;
  low: ReportMovementExtreme;
  high: ReportMovementExtreme;
  points: ReportProjectedPoint[];
  converted: { currency: string; low: ReportMovementExtreme; high: ReportMovementExtreme; points: ReportProjectedPoint[] } | null;
}

/** A balance movement's amounts in another currency, all at one rate. */
export interface ReportMovementAmounts {
  currency: string;
  opening_amount: string;
  closing_amount: string;
  money_in: string;
  money_out: string;
  net: string;
  low: ReportMovementExtreme;
  high: ReportMovementExtreme;
  points: ReportMovementPoint[];
}

export interface ReportBudget {
  category_uid: string;
  category_name: string;
  currency: string;
  budget: string;
  budget_minor: string;
  spent: string | null;
  spent_minor: string | null;
  remaining: string | null;
  remaining_minor: string | null;
  percent: number | null;
  over_budget: boolean;
  count: number;
  other_currencies: string[];
  unconverted: { currency: string; amount: string; amount_minor: string }[];
  error: string | null;
  planned: string;
  planned_minor: string;
  planned_count: number;
  planned_unconverted: { currency: string; amount: string; amount_minor: string }[];
}

export interface BudgetsReport {
  report: "budgets";
  month: string;
  from: string;
  to: string;
  budgets: ReportBudget[];
  rates: ExchangeRate[];
  conversion_error: string | null;
}

/** The return of one asset, or of several together (docs/investment-summary.md). */
export interface ReportInvestmentFigures {
  invested: string;
  value: string;
  taken_out: string;
  /** null (like total_return and return_percent) when an exchange rate for a return is missing. */
  income: string | null;
  sale_result: string;
  value_change: string;
  total_return: string | null;
  /** Two decimals; also null when invested is 0 or less. */
  return_percent: string | null;
}

export interface ReportInvestmentAsset extends ReportInvestmentFigures {
  balance: ReportBalanceRef;
  sold: boolean;
  income_by_currency: { currency: string; amount: string; count: number }[];
  /** The same figures in conversion.currency; null when a rate is missing. */
  converted: ReportInvestmentFigures | null;
  error: string | null;
}

export interface ReportInvestmentTotals extends ReportInvestmentFigures {
  currency: string;
  count: number;
}

export interface InvestmentSummaryReport {
  report: "investment-summary";
  as_of: string;
  assets: ReportInvestmentAsset[];
  hidden_count: number;
  currencies: ReportInvestmentTotals[];
  combined: ReportInvestmentTotals | null;
  conversion: ReportConversion | null;
  income_rates: ExchangeRate[];
}

export interface Preferences {
  base_currency: string;
  currencies: string[];
}

export interface User {
  uid: string;
  username: string | null;
  email: string | null;
  email_verified_at: string | null;
  display_name: string;
  preferences: Preferences;
  status: "active" | "disabled";
  has_password: boolean;
  password_updated_at: string | null;
  last_login_at: string | null;
  created_at: string;
  updated_at: string | null;
}

/** GET /api/auth/me */
export type Me = User & { base_currency_chosen: boolean };
