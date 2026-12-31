// Share (issue #247) hands a record to someone else, typically an AI agent: a
// short human summary, the record's uid and how to fetch it (REST API or MCP
// tool), and a link to its page. Phones and tablets use the system share
// sheet; elsewhere the text is copied to the clipboard. The uid is only put
// in the shared text, never rendered on the page.
import type { ReportBalanceEntry, Transaction } from "../api";
import { fmtDateTime } from "./dates";
import { TRANSACTION_TYPE_LABEL } from "./labels";

/** What a Share button hands over. */
export interface ShareInfo {
  summary: string;
  kind: string;
  uid: string;
  api: string;
  mcp?: string;
  url: string;
}

const shareText = ({ summary, kind, uid, api, mcp, url }: ShareInfo) => [
  summary,
  `${kind} uid: ${uid}`,
  `API: GET ${api}` + (mcp ? ` · MCP: ${mcp}` : ""),
  `Link: ${url}`,
].join("\n");

// A Share button's own content and timer while it shows "Copied ✓".
const copied = new WeakMap<HTMLElement, { content: ChildNode[]; timer?: number }>();

function showCopied(btn: HTMLElement) {
  const state = copied.get(btn) ?? { content: [...btn.childNodes] };
  copied.set(btn, state);
  btn.replaceChildren("Copied ✓");
  clearTimeout(state.timer);
  state.timer = setTimeout(() => btn.replaceChildren(...state.content), 2000);
}

export async function share(btn: HTMLElement, info: ShareInfo): Promise<void> {
  const text = shareText(info);
  const touch = window.matchMedia && window.matchMedia("(pointer: coarse)").matches;
  if (touch && navigator.share) {
    try {
      await navigator.share({ title: info.summary, text });
      return;
    } catch (err) {
      if (err instanceof Error && err.name === "AbortError") return; // the user closed the sheet
    }
  }
  try {
    await navigator.clipboard.writeText(text);
    showCopied(btn);
  } catch {
    // No clipboard access (e.g. plain http on another host): let the user copy it.
    window.prompt("Copy this and paste it to your AI agent:", text);
  }
}

/** What to share of a transaction. details: what follows its amount and time. */
export function transactionShareInfo(
  record: Pick<Transaction | ReportBalanceEntry, "uid" | "type" | "amount" | "currency" | "spent_at" | "note">,
  { prefix = "", sign = "", details }: { prefix?: string; sign?: string; details: (string | null | undefined)[] },
): ShareInfo {
  const parts = [`${sign}${record.amount} ${record.currency}`, fmtDateTime(record.spent_at), ...details, record.note && `“${record.note}”`];
  const uid = encodeURIComponent(record.uid);
  return {
    summary: `${prefix}${TRANSACTION_TYPE_LABEL[record.type] || record.type} transaction: ${parts.filter(Boolean).join(" · ")}`,
    kind: "Transaction", uid: record.uid,
    api: `/api/transactions/${uid}`, mcp: "get_transaction",
    url: `${location.origin}/transactions/${uid}/edit`,
  };
}
