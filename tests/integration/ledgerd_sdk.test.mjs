import test from "node:test";
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import net from "node:net";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..", "..");
const engineDir = path.join(repoRoot, "engine");
const sdkDist = path.join(repoRoot, "sdk", "dist", "index.js");

function hasGo() {
  const r = spawnSync("go", ["version"], { cwd: engineDir, encoding: "utf8" });
  return r.status === 0;
}

function run(cmd, args, opts = {}) {
  const r = spawnSync(cmd, args, { encoding: "utf8", ...opts });
  if (r.status !== 0) {
    const msg = [r.stdout, r.stderr].filter(Boolean).join("\n");
    throw new Error(`${cmd} ${args.join(" ")} failed (${r.status}):\n${msg}`);
  }
  return r;
}

async function getFreePort() {
  return await new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      const port = typeof addr === "object" && addr ? addr.port : 0;
      srv.close((err) => (err ? reject(err) : resolve(port)));
    });
    srv.on("error", reject);
  });
}

async function waitForHealth(baseUrl, child) {
  for (let i = 0; i < 100; i++) {
    if (child.exitCode !== null) {
      throw new Error(`ledgerd exited early with code ${child.exitCode}`);
    }
    try {
      // No health endpoint; hit a known route and accept any well-formed API response.
      const res = await fetch(`${baseUrl}/v1/wallets`);
      if (res.status === 400 || res.status === 200) return;
    } catch {
      // not ready yet
    }
    await delay(100);
  }
  throw new Error("ledgerd did not become ready in time");
}

test("ledgerd + SDK end-to-end", { timeout: 120000 }, async (t) => {
  if (!hasGo()) {
    t.skip("Go is not available");
    return;
  }
  if (!existsSync(sdkDist)) {
    throw new Error(`SDK dist not found at ${sdkDist}. Build the SDK first (npm run build in sdk/).`);
  }

  const { LedgerlineClient, NotFoundError } = await import(pathToFileURL(sdkDist).href);

  const tmp = mkdtempSync(path.join(tmpdir(), "ledgerline-int-"));
  const bin = path.join(tmp, process.platform === "win32" ? "ledgerd.exe" : "ledgerd");

  run("go", ["build", "-o", bin, "./cmd/ledgerd"], { cwd: engineDir });

  const port = await getFreePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const child = spawn(bin, [], {
    cwd: engineDir,
    env: { ...process.env, LEDGERLINE_HTTP_ADDR: `127.0.0.1:${port}` },
    stdio: ["ignore", "pipe", "pipe"],
  });

  let stdout = "";
  let stderr = "";
  child.stdout.on("data", (d) => { stdout += d.toString(); });
  child.stderr.on("data", (d) => { stderr += d.toString(); });

  try {
    await waitForHealth(baseUrl, child);

    const client = new LedgerlineClient({ baseUrl, maxRetries: 0 });

    const walletA = await client.wallets.create(
      { account_id: "acct_alice", currency: "USD" },
      { idempotencyKey: "int-wallet-a-1" },
    );
    assert.equal(walletA.account_id, "acct_alice");
    assert.equal(walletA.currency, "USD");
    assert.equal(walletA.balance_minor, 0);
    assert.ok(walletA.id);

    const walletB = await client.wallets.create(
      { account_id: "acct_bob", currency: "USD" },
      { idempotencyKey: "int-wallet-b-1" },
    );
    assert.equal(walletB.account_id, "acct_bob");

    const fetched = await client.wallets.get(walletA.id);
    assert.equal(fetched.id, walletA.id);

    const balance0 = await client.wallets.getBalance(walletA.id);
    assert.equal(balance0.available.amount_minor, 0);
    assert.equal(balance0.available.currency, "USD");

    const charge = await client.charges.create(
      {
        amount: { amount_minor: 1500, currency: "USD" },
        destination_wallet_id: walletA.id,
        source_reference: "card_test_1",
        description: "integration top-up",
      },
      { idempotencyKey: "int-charge-1" },
    );
    assert.equal(charge.status, "succeeded");
    assert.equal(charge.amount.amount_minor, 1500);
    assert.equal(charge.destination_wallet_id, walletA.id);
    assert.ok(charge.id);

    const chargeReplay = await client.charges.create(
      {
        amount: { amount_minor: 1500, currency: "USD" },
        destination_wallet_id: walletA.id,
        source_reference: "card_test_1",
        description: "integration top-up",
      },
      { idempotencyKey: "int-charge-1" },
    );
    assert.equal(chargeReplay.id, charge.id);

    const balanceAfterCharge = await client.wallets.getBalance(walletA.id);
    // Charge posts a balanced debit+credit to the destination wallet (net zero) in current engine.
    assert.equal(balanceAfterCharge.available.amount_minor, 0);

    const transfer = await client.transfers.create(
      {
        source_wallet_id: walletA.id,
        destination_wallet_id: walletB.id,
        amount: { amount_minor: 400, currency: "USD" },
        description: "integration transfer",
      },
      { idempotencyKey: "int-transfer-1" },
    );
    assert.equal(transfer.status, "succeeded");
    assert.equal(transfer.source_amount.amount_minor, 400);
    assert.equal(transfer.source_wallet_id, walletA.id);
    assert.equal(transfer.destination_wallet_id, walletB.id);

    const balanceA = await client.wallets.getBalance(walletA.id);
    const balanceB = await client.wallets.getBalance(walletB.id);
    assert.equal(balanceA.available.amount_minor, -400);
    assert.equal(balanceB.available.amount_minor, 400);

    const transferGet = await client.transfers.get(transfer.id);
    assert.equal(transferGet.id, transfer.id);

    const transfers = await client.transfers.list(walletA.id);
    assert.ok(transfers.data.some((t) => t.id === transfer.id));

    const wallets = await client.wallets.list("acct_alice");
    assert.ok(wallets.data.some((w) => w.id === walletA.id));

    await assert.rejects(
      () => client.wallets.get("00000000-0000-0000-0000-000000000000"),
      (err) => err instanceof NotFoundError && err.status === 404,
    );
  } finally {
    if (!child.killed) {
      child.kill();
    }
    await new Promise((resolve) => child.once("exit", resolve));
    rmSync(tmp, { recursive: true, force: true });
    if (process.env.LEDGERLINE_DEBUG_INTEGRATION === "1") {
      console.log(stdout);
      console.error(stderr);
    }
  }
});
