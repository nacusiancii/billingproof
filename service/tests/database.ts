import { randomBytes } from "node:crypto";
import type { TestContext } from "node:test";
import { Pool } from "pg";

// Never use the service's DATABASE_URL implicitly. Each test owns just its schema.
export async function testDatabase(t: TestContext) {
  const databaseUrl = process.env.TEST_DATABASE_URL;
  if (!databaseUrl) throw new Error("Set TEST_DATABASE_URL to a test Postgres database (see README).");
  const schema = "bp_test_" + randomBytes(12).toString("hex");
  const admin = new Pool({ connectionString: databaseUrl, enableChannelBinding: true });
  try {
    await admin.query(`CREATE SCHEMA ${schema}`);
  } catch (error) {
    await admin.end();
    throw error;
  }
  t.after(async () => {
    try {
      await admin.query(`DROP SCHEMA ${schema} CASCADE`);
    } finally {
      await admin.end();
    }
  });
  return { databaseUrl, schema };
}
