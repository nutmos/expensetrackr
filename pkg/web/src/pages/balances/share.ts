import type { Balance, ReportBalanceRef } from "../../api";
import { fmtBalance } from "../../lib/format";
import { BALANCE_TYPE_LABEL } from "../../lib/labels";
import type { ShareInfo } from "../../lib/share";
import { amountName } from "../statement";

/**
 * What the Share buttons (issue #247) hand over for a balance. url: its
 * transactions page, by default without a date range.
 */
export function balanceShareInfo(balance: Balance | ReportBalanceRef, amount: string | null, url?: string, period?: string): ShareInfo {
  const parts = [BALANCE_TYPE_LABEL[balance.type] || balance.type, balance.currency, `${amountName(balance.kind).toLowerCase()} ${fmtBalance(amount)}`];
  if (period) parts.push(`period: ${period}`);
  const uid = encodeURIComponent(balance.uid);
  return {
    summary: `Balance “${balance.name}” (${parts.join(" · ")})`,
    kind: "Balance", uid: balance.uid,
    api: `/api/balances/${uid}`, mcp: "get_balance",
    url: url || `${location.origin}/balances/${uid}`,
  };
}
