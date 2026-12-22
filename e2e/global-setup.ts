// Starts the system under test for the whole run:
//
//  1. creates a fresh, uniquely named schema in the test database
//     (E2E_DATABASE_URL, else EXPENSE_TEST_DATABASE_URL, which `make` sets),
//  2. builds the real server binary from ./cmd/server (unless E2E_SERVER_BIN
//     names one) and starts it against that schema on E2E_PORT,
//  3. waits for GET /api/healthz.
//
// The returned teardown stops the server and drops the schema, so a run
// never touches the development data and always starts on first run (no
// account yet), which first-run.setup.ts relies on.
import { spawn, execFileSync, type ChildProcess } from "node:child_process";
import { randomBytes } from "node:crypto";
import { createWriteStream, mkdirSync } from "node:fs";
import path from "node:path";
import { Client } from "pg";
import type { FullConfig } from "@playwright/test";
import { baseURL, port, repoRoot, resultsDir } from "./env";

function databaseURL(): string {
  const url = process.env.E2E_DATABASE_URL || process.env.EXPENSE_TEST_DATABASE_URL;
  if (!url) {
    throw new Error(
      "E2E tests need Postgres: set E2E_DATABASE_URL or EXPENSE_TEST_DATABASE_URL " +
        "(`make db-up` starts one and `make e2e` sets the URL).",
    );
  }
  return url;
}

// The same URL with search_path=<schema> (as helper.WithSearchPath does):
// pgx sends unknown URL parameters to the server as session settings.
function withSearchPath(url: string, schema: string): string {
  return url + (url.includes("?") ? "&" : "?") + "search_path=" + schema;
}

function buildServer(): string {
  // E2E_SERVER_BIN: an already built server (relative paths are from the repo root).
  if (process.env.E2E_SERVER_BIN) return path.resolve(repoRoot, process.env.E2E_SERVER_BIN);
  const bin = path.join(repoRoot, "bin", "expense-server-e2e");
  execFileSync("make", ["web"], { cwd: repoRoot, stdio: "inherit" }); // the page's scripts, embedded in the server
  execFileSync(process.env.GO || "go", ["build", "-o", bin, "./cmd/server"], {
    cwd: repoRoot,
    stdio: "inherit",
    env: { ...process.env, CGO_ENABLED: process.env.CGO_ENABLED || "0" },
  });
  return bin;
}

async function waitHealthy(server: ChildProcess, timeoutMs: number, spawnError: () => Error | undefined): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  let last = "";
  while (Date.now() < deadline) {
    const err = spawnError();
    if (err) throw new Error(`cannot start expense-server: ${err.message}`);
    if (server.exitCode !== null) throw new Error(`expense-server exited with code ${server.exitCode}; see ${resultsDir}/server.log`);
    try {
      const res = await fetch(baseURL + "/api/healthz");
      if (res.ok) return;
      last = `HTTP ${res.status}`;
    } catch (err) {
      last = String(err);
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`expense-server did not become healthy at ${baseURL} within ${timeoutMs} ms (${last}); see ${resultsDir}/server.log`);
}

export default async function globalSetup(_config: FullConfig): Promise<() => Promise<void>> {
  const url = databaseURL();
  const schema = "e2e_" + randomBytes(6).toString("hex");
  const admin = new Client({ connectionString: url });
  await admin.connect();
  await admin.query(`CREATE SCHEMA ${schema}`);
  await admin.end();

  const dropSchema = async () => {
    if (process.env.E2E_KEEP_SCHEMA) {
      console.log(`E2E_KEEP_SCHEMA set: keeping schema ${schema}`);
      return;
    }
    const c = new Client({ connectionString: url });
    await c.connect();
    await c.query(`DROP SCHEMA IF EXISTS ${schema} CASCADE`);
    await c.end();
  };

  let server: ChildProcess | undefined;
  try {
    const bin = buildServer();
    mkdirSync(resultsDir, { recursive: true });
    const log = createWriteStream(path.join(resultsDir, "server.log"));
    server = spawn(bin, ["-addr", `127.0.0.1:${port}`], {
      cwd: repoRoot,
      env: {
        ...process.env,
        EXPENSE_DATABASE_URL: withSearchPath(url, schema),
        // No test needs live exchange rates; a closed local port makes any
        // accidental lookup fail fast instead of reaching the internet.
        EXPENSE_FX_URL: "http://127.0.0.1:9/v1",
      },
      stdio: ["ignore", "pipe", "pipe"],
    });
    let spawnError: Error | undefined;
    server.on("error", (err) => { spawnError = err; });
    server.stdout?.pipe(log);
    server.stderr?.pipe(log);
    await waitHealthy(server, 30_000, () => spawnError);
  } catch (err) {
    server?.kill("SIGTERM");
    await dropSchema();
    throw err;
  }

  return async () => {
    if (server && server.exitCode === null) {
      const exited = new Promise((r) => server!.once("exit", r));
      server.kill("SIGTERM");
      await Promise.race([exited, new Promise((r) => setTimeout(r, 10_000))]);
    }
    await dropSchema();
  };
}
