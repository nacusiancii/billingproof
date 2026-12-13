import fs from "node:fs";
import path from "node:path";
import { createApp } from "./app.js";
import { BillingProofService } from "./stripeService.js";

function loadOptionalEnvFile(envPath: string): void {
  if (!fs.existsSync(envPath)) return;
  const lines = fs.readFileSync(envPath, "utf8").split(/\r?\n/);
  for (const line of lines) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const eq = trimmed.indexOf("=");
    if (eq <= 0) continue;
    const key = trimmed.slice(0, eq).trim();
    let val = trimmed.slice(eq + 1).trim();
    if ((val.startsWith('"') && val.endsWith('"')) || (val.startsWith("'") && val.endsWith("'"))) {
      val = val.slice(1, -1);
    }
    if (!(key in process.env)) {
      process.env[key] = val;
    }
  }
}

const explicitEnvFile = process.env.BILLINGPROOF_ENV_FILE;
if (explicitEnvFile) {
  loadOptionalEnvFile(explicitEnvFile);
} else {
  loadOptionalEnvFile(path.resolve(process.cwd(), ".env"));
}

const port = Number(process.env.PORT || 4300);
const publicUrl =
  process.env.PUBLIC_URL ||
  process.env.RENDER_EXTERNAL_URL ||
  `http://127.0.0.1:${port}`;
const dataFile = process.env.DATA_FILE ?? path.resolve(process.cwd(), ".data/service-state.json");

const service = new BillingProofService({
  stripeSecretKey: process.env.STRIPE_SECRET_KEY,
  publicUrl,
  dataFile,
});

const app = createApp(service);
app.listen(port, "0.0.0.0", () => {
  console.log(`[billingproof-service] Listening on http://0.0.0.0:${port} (mode=${service.mode}, publicUrl=${publicUrl})`);
});
