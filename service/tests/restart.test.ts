import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { tmpdir } from "node:os";
import { fileURLToPath } from "node:url";
import test from "node:test";
import { testDatabase } from "./database.js";

async function start(db: Awaited<ReturnType<typeof testDatabase>>, cwd = process.cwd()) {
  const server = fileURLToPath(new URL("../src/server.ts", import.meta.url));
  const child = spawn(process.execPath, ["--import", import.meta.resolve("tsx"), server], {
    cwd,
    env: {
      PORT: "0",
      BILLINGPROOF_ENV_FILE: "/dev/null",
      DATABASE_URL: db.databaseUrl,
      BILLINGPROOF_DB_SCHEMA: db.schema,
    },
    stdio: ["ignore", "pipe", "inherit"],
  });
  const exit = once(child, "exit");
  const stop = async () => {
    child.kill("SIGKILL"); // No shutdown hook or in-memory flush.
    await exit;
  };
  try {
    const [line] = await Promise.race([once(child.stdout, "data"), exit]);
    const port = /Listening on port (\d+) \(mode=LOCAL_SIM\)/.exec(String(line))?.[1];
    assert.ok(port, "Expected service to start in Stripe simulation mode");
    return {
      stop,
      async request(path: string, key?: string, body?: object, status: number | null = 200) {
        const r = await fetch(`http://127.0.0.1:${port}/v1/${path}`, {
          method: body ? "POST" : "GET",
          headers: { "Content-Type": "application/json", "X-API-Key": key ?? "" },
          body: JSON.stringify(body),
        });
        if (status === null) return r.status;
        assert.equal(r.status, status);
        return r.json();
      },
    };
  } catch (error) {
    await stop();
    throw error;
  }
}

test("balances, run receipts and checkout ownership survive process and disk replacement", async (t) => {
  const db = await testDatabase(t);
  const run = { runId: "first", targetName: "App", transitions: 2, failingInvariantIds: ["INV-IDEM"] };
  const first = await start(db);
  let key, receipt, sessionId, before;
  try {
    key = (await first.request("accounts", undefined, {}, 201)).apiKey;
    receipt = (await first.request("runs", key, run)).receipt;
    sessionId = (await first.request("topup", key, {})).sessionId;
    before = await first.request("budget", key);
    assert.equal(before.totalSpentCents, 52);
  } finally {
    await first.stop();
  }

  const second = await start(db, tmpdir());
  try {
    assert.deepEqual(await second.request("budget", key), before);
    assert.deepEqual((await second.request("runs", key)).runs[0].receipt, receipt);
    const peer = await start(db);
    try {
      const duplicate = { ...run, runId: "second" };
      const results = await Promise.all([second, peer].map(s => s.request("runs", key, duplicate)));
      assert.deepEqual(results.map(r => r.idempotentReplay).sort(), [false, true]);
      assert.equal(results[0].receipt.defectsMetered, 0);
      const confirms = await Promise.all(
        [second, peer].map(s => s.request("topup/confirm", key, { sessionId }, null))
      );
      assert.deepEqual(confirms.sort(), [200, 409]);
    } finally {
      await peer.stop();
    }
  } finally {
    await second.stop();
  }

  const third = await start(db);
  try {
    await third.request("topup/confirm", key, { sessionId }, 409);
    const after = await third.request("budget", key);
    assert.equal(after.topUpCreditsCents, 1000);
    assert.equal(after.breakerLimit, 300);
    assert.equal(after.remainingCreditsCents, 1446);
    assert.equal(after.breakerUsed, 4);

    // Push the first run off the history page without losing replay protection.
    for (let i = 0; i < 99; i++) {
      await third.request("runs", key, { ...run, transitions: 1, runId: "other-" + i });
    }
    const { runs } = await third.request("runs", key);
    assert.equal(runs.length, 100);
    assert.equal(runs[0].runId, "other-98");
    assert.equal(runs[99].runId, "second");
    const replay = await third.request("runs", key, run);
    assert.equal(replay.idempotentReplay, true);
    assert.deepEqual(replay.receipt, receipt);
    assert.equal((await third.request("budget", key)).breakerUsed, 103);
  } finally {
    await third.stop();
  }
});
