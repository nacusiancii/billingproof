import { createHash } from "node:crypto";
import { Pool, type PoolClient } from "pg";
import type { SharedMetersState, StoredRun, TenantRecord } from "./types.js";

function fingerprint(apiKey: string): Buffer {
  return createHash("sha256").update(apiKey).digest();
}

export class ServiceStore {
  private readonly pool: Pool;
  private readonly pendingWrites = new Map<string, Promise<unknown>>();

  constructor(databaseUrl: string, private readonly schema = "billingproof") {
    if (!databaseUrl?.trim()) throw new Error("DATABASE_URL is required");
    if (!/^[a-z][a-z0-9_]{0,62}$/.test(schema)) throw new Error("Invalid database schema");
    this.pool = new Pool({
      connectionString: databaseUrl, max: 5, connectionTimeoutMillis: 10_000,
      enableChannelBinding: true,
    });
    this.pool.on("error", () => console.error("Postgres disconnected an idle client"));
  }

  close() {
    return this.pool.end();
  }

  private async transaction<T>(work: (db: PoolClient) => Promise<T>): Promise<T> {
    const db = await this.pool.connect();
    let discard = false;
    try {
      await db.query("BEGIN");
      const result = await work(db);
      await db.query("COMMIT");
      return result;
    } catch (err) {
      await db.query("ROLLBACK").catch(() => { discard = true; });
      throw err;
    } finally {
      db.release(discard);
    }
  }

  async init(): Promise<void> {
    const s = this.schema;
    await this.transaction(async (db) => {
      // Serialize first boot when two instances start on an empty database.
      await db.query("SELECT pg_advisory_xact_lock(hashtext($1))", [s]);
      await db.query(`
        CREATE SCHEMA IF NOT EXISTS ${s};
        CREATE TABLE IF NOT EXISTS ${s}.accounts (
          "tenantId" text PRIMARY KEY,
          key_hash bytea UNIQUE NOT NULL,
          name text NOT NULL,
          email text NOT NULL,
          "createdAt" timestamptz NOT NULL,
          "customerId" text NOT NULL,
          "creditGrantId" text,
          "starterCreditsCents" integer NOT NULL,
          "topUpCreditsCents" integer NOT NULL DEFAULT 0,
          "computeSpentCents" integer NOT NULL DEFAULT 0,
          "outcomeSpentCents" integer NOT NULL DEFAULT 0,
          "transitionsUsed" integer NOT NULL DEFAULT 0,
          "breakerLimit" integer NOT NULL,
          "uniqueDefectsCaught" text[] NOT NULL DEFAULT '{}',
          "recentMeterEvents" jsonb NOT NULL DEFAULT '[]',
          "lastCheckoutUrl" text,
          "lastCheckoutSessionId" text
        );
        CREATE TABLE IF NOT EXISTS ${s}.runs (
          tenant_id text NOT NULL REFERENCES ${s}.accounts,
          run_id text NOT NULL,
          seq bigint GENERATED ALWAYS AS IDENTITY,
          details jsonb NOT NULL,
          PRIMARY KEY (tenant_id, run_id)
        );
        CREATE INDEX IF NOT EXISTS runs_latest ON ${s}.runs (tenant_id, seq DESC);
        CREATE TABLE IF NOT EXISTS ${s}.checkouts (
          session_id text PRIMARY KEY,
          tenant_id text NOT NULL REFERENCES ${s}.accounts,
          applied_at timestamptz
        );
        CREATE TABLE IF NOT EXISTS ${s}.shared_meters (
          singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
          "transitionMeterId" text,
          "transitionMeterEventName" text NOT NULL DEFAULT 'bp_chaos_transition',
          "defectMeterId" text,
          "defectMeterEventName" text NOT NULL DEFAULT 'bp_defect_caught'
        );
        INSERT INTO ${s}.shared_meters DEFAULT VALUES ON CONFLICT DO NOTHING;
      `);
    });
  }

  async meters(): Promise<SharedMetersState> {
    return (await this.pool.query(`SELECT * FROM ${this.schema}.shared_meters`)).rows[0];
  }

  async provisionMeters(provision: (meters: SharedMetersState) => Promise<void>): Promise<SharedMetersState> {
    return this.transaction(async (db) => {
      const table = this.schema + ".shared_meters";
      const { rows: [m] } = await db.query<SharedMetersState>(`SELECT * FROM ${table} FOR UPDATE`);
      if (!m.transitionMeterId || !m.defectMeterId) {
        await provision(m);
        await db.query(`UPDATE ${table} SET "transitionMeterId"=$1, "transitionMeterEventName"=$2,
          "defectMeterId"=$3, "defectMeterEventName"=$4`,
          [m.transitionMeterId, m.transitionMeterEventName, m.defectMeterId, m.defectMeterEventName]);
      }
      return m;
    });
  }

  async createAccount(apiKey: string, t: Pick<TenantRecord,
    "tenantId" | "name" | "email" | "createdAt" | "customerId" | "creditGrantId" | "starterCreditsCents" | "breakerLimit">): Promise<void> {
    await this.pool.query(`INSERT INTO ${this.schema}.accounts
      ("tenantId", key_hash, name, email, "createdAt", "customerId", "creditGrantId",
       "starterCreditsCents", "breakerLimit") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
      [t.tenantId, fingerprint(apiKey), t.name, t.email, t.createdAt, t.customerId, t.creditGrantId,
        t.starterCreditsCents, t.breakerLimit]);
  }

  async tenantId(apiKey: string): Promise<string | undefined> {
    const result = await this.pool.query(`SELECT "tenantId" FROM ${this.schema}.accounts WHERE key_hash=$1`,
      [fingerprint(apiKey)]);
    return result.rows[0]?.tenantId;
  }

  async account(tenantId: string): Promise<TenantRecord> {
    const result = await this.pool.query(`SELECT * FROM ${this.schema}.accounts WHERE "tenantId"=$1`, [tenantId]);
    return result.rows[0];
  }

  async withAccount<T>(tenantId: string, work: (t: TenantRecord, db: PoolClient) => Promise<T>): Promise<T> {
    // Queue locally before checkout so one busy account cannot tie up the whole
    // pool waiting on itself. The database lock still coordinates other servers.
    const previous = this.pendingWrites.get(tenantId);
    const write = () => this.transaction(async (db) => {
      const { rows: [t] } = await db.query<TenantRecord>(
        `SELECT * FROM ${this.schema}.accounts WHERE "tenantId"=$1 FOR UPDATE`, [tenantId]);
      const result = await work(t, db);
      await db.query(`UPDATE ${this.schema}.accounts SET "creditGrantId"=$2,
        "topUpCreditsCents"=$3, "computeSpentCents"=$4, "outcomeSpentCents"=$5,
        "transitionsUsed"=$6, "breakerLimit"=$7, "uniqueDefectsCaught"=$8, "recentMeterEvents"=$9,
        "lastCheckoutUrl"=$10, "lastCheckoutSessionId"=$11 WHERE "tenantId"=$1`,
        [tenantId, t.creditGrantId, t.topUpCreditsCents, t.computeSpentCents, t.outcomeSpentCents,
          t.transitionsUsed, t.breakerLimit, t.uniqueDefectsCaught, JSON.stringify(t.recentMeterEvents),
          t.lastCheckoutUrl, t.lastCheckoutSessionId]);
      return result;
    });
    const pending = previous ? previous.then(write, write) : write();
    this.pendingWrites.set(tenantId, pending);
    try {
      return await pending;
    } finally {
      if (this.pendingWrites.get(tenantId) === pending) this.pendingWrites.delete(tenantId);
    }
  }

  async findRun(db: PoolClient, tenantId: string, runId: string): Promise<StoredRun | undefined> {
    const result = await db.query(`SELECT details FROM ${this.schema}.runs WHERE tenant_id=$1 AND run_id=$2`,
      [tenantId, runId]);
    return result.rows[0]?.details;
  }

  async addRun(db: PoolClient, tenantId: string, run: StoredRun) {
    await db.query(`INSERT INTO ${this.schema}.runs (tenant_id,run_id,details) VALUES ($1,$2,$3)`,
      [tenantId, run.runId, run]);
  }

  async listRuns(tenantId: string): Promise<StoredRun[]> {
    const { rows } = await this.pool.query(
      `SELECT details FROM ${this.schema}.runs WHERE tenant_id=$1 ORDER BY seq DESC LIMIT 100`, [tenantId]);
    return rows.map((r) => r.details);
  }

  async addCheckout(db: PoolClient, sessionId: string, tenantId: string) {
    await db.query(`INSERT INTO ${this.schema}.checkouts (session_id, tenant_id) VALUES ($1,$2)`,
      [sessionId, tenantId]);
  }

  async checkoutOwner(sessionId: string): Promise<string | undefined> {
    const result = await this.pool.query(`SELECT tenant_id FROM ${this.schema}.checkouts WHERE session_id=$1`, [sessionId]);
    return result.rows[0]?.tenant_id;
  }

  async isPending(db: PoolClient, sessionId: string): Promise<boolean> {
    const result = await db.query(`SELECT 1 FROM ${this.schema}.checkouts WHERE session_id=$1 AND applied_at IS NULL`, [sessionId]);
    return result.rowCount === 1;
  }

  async markApplied(db: PoolClient, sessionId: string) {
    await db.query(`UPDATE ${this.schema}.checkouts SET applied_at=now() WHERE session_id=$1`, [sessionId]);
  }
}
