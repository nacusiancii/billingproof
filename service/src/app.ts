import cors from "cors";
import express, { type Express, type NextFunction, type Request, type Response } from "express";
import type { BillingProofService } from "./stripeService.js";
import type { RecordRunInput } from "./types.js";

export interface AppOptions {
  /** Max POST /v1/accounts requests per IP per hour (0 = disabled, default 20). */
  accountRateLimitPerHour?: number;
  /** Optional shared secret required in X-Provision-Token header on POST /v1/accounts. */
  provisionToken?: string;
}

function extractApiKey(req: Request): string {
  const header = req.header("x-api-key")?.trim();
  if (header) return header;
  const auth = req.header("authorization")?.trim();
  if (auth?.toLowerCase().startsWith("bearer ")) {
    return auth.slice(7).trim();
  }
  return "";
}

export function createApp(service: BillingProofService, opts: AppOptions = {}): Express {
  const app = express();
  const startedAt = Date.now();
  const rateLimitPerHour = opts.accountRateLimitPerHour ?? Number(process.env.ACCOUNT_RATE_LIMIT_PER_HOUR ?? 20);
  const provisionToken = (opts.provisionToken ?? process.env.BILLINGPROOF_PROVISION_TOKEN ?? "").trim();
  const accountTimestampsByIp = new Map<string, number[]>();

  app.set("trust proxy", 1);
  app.use(cors());
  app.use(express.json({ limit: "1mb" }));

  const requireTenant = async (req: Request, res: Response, next: NextFunction) => {
    const apiKey = extractApiKey(req);
    if (!apiKey) {
      res.status(401).json({ error: "UNAUTHORIZED", message: "Missing X-API-Key header." });
      return;
    }
    let tenantId;
    try {
      tenantId = await service.tenantId(apiKey);
    } catch {
      res.status(503).json({ error: "STORAGE_UNAVAILABLE" });
      return;
    }
    if (!tenantId) {
      res.status(401).json({ error: "UNAUTHORIZED", message: "Invalid X-API-Key." });
      return;
    }
    res.locals.tenantId = tenantId;
    next();
  };

  app.get("/health", (_req, res) => {
    res.status(200).json({
      ok: true,
      service: "billingproof-service",
      mode: service.mode,
      uptimeSeconds: Math.floor((Date.now() - startedAt) / 1000),
    });
  });

  app.get("/ready", async (_req, res) => {
    try {
      await service.checkReady();
      res.status(200).json({ ok: true, deploymentId: process.env.RAILWAY_DEPLOYMENT_ID });
    } catch {
      res.status(503).json({ ok: false });
    }
  });

  app.post("/v1/accounts", async (req, res) => {
    if (provisionToken && req.header("x-provision-token")?.trim() !== provisionToken) {
      res.status(403).json({
        error: "PROVISION_TOKEN_REQUIRED",
        message: "Valid X-Provision-Token header required to create accounts.",
      });
      return;
    }

    if (rateLimitPerHour > 0) {
      const ip = req.ip || req.socket.remoteAddress || "unknown";
      const now = Date.now();
      const cutoff = now - 3600_000;
      const recent = (accountTimestampsByIp.get(ip) ?? []).filter((ts) => ts > cutoff);
      if (recent.length >= rateLimitPerHour) {
        res.status(429).json({
          error: "RATE_LIMITED",
          message: `Account creation rate limit (${rateLimitPerHour}/hour) exceeded.`,
        });
        return;
      }
      recent.push(now);
      accountTimestampsByIp.set(ip, recent);
    }

    try {
      const body = (req.body ?? {}) as { name?: string; email?: string };
      const created = await service.createAccount({
        name: body.name,
        email: body.email,
      });
      res.status(201).json(created);
    } catch {
      res.status(500).json({
        error: "ACCOUNT_PROVISION_FAILED",
      });
    }
  });

  app.get("/v1/budget", requireTenant, async (_req, res) => {
    const tenantId = String(res.locals.tenantId);
    try {
      res.status(200).json(await service.getBudget(tenantId));
    } catch {
      res.status(503).json({ error: "STORAGE_UNAVAILABLE" });
    }
  });

  app.post("/v1/runs", requireTenant, async (req, res) => {
    try {
      const tenantId = String(res.locals.tenantId);
      const body = (req.body ?? {}) as RecordRunInput;
      if (!body.targetName || typeof body.transitions !== "number") {
        res.status(400).json({
          error: "INVALID_REQUEST",
          message: "targetName (string) and transitions (number) are required.",
        });
        return;
      }

      const result = await service.recordRun(tenantId, body);
      if (!result.ok) {
        res.status(result.statusCode).json(result.body);
        return;
      }
      res.status(200).json({
        runId: result.runId,
        receipt: result.receipt,
        idempotentReplay: Boolean(result.idempotentReplay),
      });
    } catch {
      res.status(500).json({
        error: "RECORD_RUN_FAILED",
      });
    }
  });

  app.get("/v1/runs", requireTenant, async (_req, res) => {
    const tenantId = String(res.locals.tenantId);
    try {
      res.status(200).json({ runs: await service.listRuns(tenantId) });
    } catch {
      res.status(503).json({ error: "STORAGE_UNAVAILABLE" });
    }
  });

  app.post("/v1/topup", requireTenant, async (_req, res) => {
    try {
      const tenantId = String(res.locals.tenantId);
      const topup = await service.createTopUp(tenantId);
      res.status(200).json(topup);
    } catch {
      res.status(500).json({
        error: "TOPUP_CREATE_FAILED",
      });
    }
  });

  app.post("/v1/topup/confirm", requireTenant, async (req, res) => {
    try {
      const tenantId = String(res.locals.tenantId);
      const sessionId = String((req.body as { sessionId?: string })?.sessionId ?? "");
      const out = await service.confirmTopUp({ sessionId, tenantId });
      if (!out.ok) {
        res.status(out.statusCode).json({ error: "TOPUP_CONFIRM_REJECTED", message: out.reason });
        return;
      }
      res.status(200).json({
        creditedCents: 1000,
        transitionsAdded: 100,
        budget: out.budget,
      });
    } catch {
      res.status(500).json({
        error: "TOPUP_CONFIRM_FAILED",
      });
    }
  });

  app.get("/topup/success", async (req, res) => {
    try {
      const sessionId = typeof req.query.session_id === "string" ? req.query.session_id : "";
      const out = await service.confirmTopUp({ sessionId });
      if (!out.ok) {
        res.status(out.statusCode).json({ ok: false, message: out.reason });
        return;
      }
      res.status(200).json({
        ok: true,
        message: "Top-up confirmed: +$10.00 / +100 transitions applied.",
        budget: out.budget,
      });
    } catch {
      res.status(500).json({
        ok: false,
      });
    }
  });

  app.get("/topup/cancel", (_req, res) => {
    res.status(200).json({ ok: false, message: "Top-up canceled. No charges were applied." });
  });

  return app;
}
