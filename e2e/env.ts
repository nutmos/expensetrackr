// Settings shared by the Playwright config, the global setup and the tests.
import path from "node:path";

export const repoRoot = path.resolve(__dirname, "..");
export const e2eRoot = __dirname;

// The server listens on 127.0.0.1:E2E_PORT (default 18080, away from the
// usual 8080 so a running dev server is not in the way).
export const port = Number(process.env.E2E_PORT || 18080);
export const baseURL = `http://127.0.0.1:${port}`;

// Where the server log and Playwright's output go (git-ignored).
export const resultsDir = path.join(e2eRoot, "test-results");

// Session of the first account, created through the web page by
// tests/first-run.setup.ts and used to register one account per test.
export const ownerStatePath = path.join(e2eRoot, ".auth", "owner.json");
export const ownerPassword = "first-run-password-1";
