// Calling the JSON API.
import type { ApiError, Reply } from "../api";

export interface Answer<T> {
  res: Response;
  /** {} when the response has no readable JSON. */
  body: T;
}

async function answer<T>(request: Promise<Response>): Promise<Answer<T>> {
  const res = await request;
  return { res, body: await res.json().catch(() => ({})) };
}

export const getJSON = <T>(url: string): Promise<Answer<Reply<T>>> => answer(fetch(url));

/** T: the whole body, e.g. Reply<Balance> or VersionedReply<Balance>. */
export function sendJSON<T>(method: "POST" | "PUT", url: string, payload: unknown, headers?: Record<string, string>): Promise<Answer<T>> {
  return answer(fetch(url, {
    method,
    headers: { "Content-Type": "application/json", ...headers },
    body: JSON.stringify(payload),
  }));
}

/** A request without a body, such as DELETE. */
export const send = <T>(method: "POST" | "DELETE", url: string, headers?: Record<string, string>): Promise<Answer<Reply<T>>> =>
  answer(fetch(url, { method, headers }));

/** Optimistic locking: a record's ETag value for If-Match. */
export const ifMatch = (version: number) => ({ "If-Match": `"${version}"` });

/** The message of anything thrown. */
export const errText = (err: unknown): string => (err instanceof Error ? err.message : String(err));
export const networkError = (err: unknown): string => "Network error: " + errText(err);

/** Why a request was refused: its field errors, else its error, else fallback. */
export const refusal = (body: Partial<ApiError>, fallback: string): string =>
  Object.values(body.fields || {}).join("; ") || body.error || fallback;

/**
 * Tells answers that are still wanted from those of a page or filter that was
 * left meanwhile. begin() starts a request and overtakes the earlier ones;
 * join() belongs to the latest one. Both return whether that is still so.
 */
export function requestTracker() {
  let latest = 0;
  const join = () => {
    const joined = latest;
    return () => joined === latest;
  };
  return {
    join,
    begin: () => { latest++; return join(); },
    cancel: () => { latest++; },
  };
}

/** work over items, at most limit at a time; the results in the items' order. */
export async function mapLimit<T, R>(items: T[], limit: number, work: (item: T, i: number) => Promise<R>): Promise<R[]> {
  const results = new Array<R>(items.length);
  let next = 0;
  const worker = async () => {
    while (next < items.length) {
      const i = next++;
      results[i] = await work(items[i], i);
    }
  };
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker));
  return results;
}
