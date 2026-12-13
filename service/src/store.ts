import fs from "node:fs";
import path from "node:path";
import type { SharedMetersState, TenantRecord } from "./types.js";

const FORBIDDEN_KEYS = new Set(["__proto__", "constructor", "prototype"]);

function createDefaultMeters(): SharedMetersState {
  return {
    transitionMeterId: null,
    transitionMeterEventName: "bp_chaos_transition",
    defectMeterId: null,
    defectMeterEventName: "bp_defect_caught",
  };
}

interface PersistedState {
  sharedMeters: SharedMetersState;
  tenants: Record<string, TenantRecord>;
  sessionToApiKey: Record<string, string>;
}

export class ServiceStore {
  private readonly filePath: string | null;
  readonly sharedMeters: SharedMetersState;
  private readonly tenants = new Map<string, TenantRecord>();
  private readonly sessionToApiKey = new Map<string, string>();

  constructor(dataFile?: string | null) {
    this.sharedMeters = createDefaultMeters();
    if (!dataFile || dataFile === ":memory:" || dataFile === "memory") {
      this.filePath = null;
      return;
    }
    this.filePath = path.resolve(dataFile);
    this.load();
  }

  private load(): void {
    if (!this.filePath || !fs.existsSync(this.filePath)) return;
    try {
      const parsed = JSON.parse(fs.readFileSync(this.filePath, "utf8")) as Partial<PersistedState>;
      if (parsed.sharedMeters && typeof parsed.sharedMeters === "object") {
        Object.assign(this.sharedMeters, parsed.sharedMeters);
      }
      if (parsed.tenants && typeof parsed.tenants === "object") {
        for (const [k, v] of Object.entries(parsed.tenants)) {
          if (!FORBIDDEN_KEYS.has(k) && v && typeof v === "object") {
            this.tenants.set(k, v);
          }
        }
      }
      if (parsed.sessionToApiKey && typeof parsed.sessionToApiKey === "object") {
        for (const [k, v] of Object.entries(parsed.sessionToApiKey)) {
          if (!FORBIDDEN_KEYS.has(k) && typeof v === "string") {
            this.sessionToApiKey.set(k, v);
          }
        }
      }
    } catch {
      // start with clean state if file is unreadable/corrupt
    }
  }

  save(): void {
    if (!this.filePath) return;
    const dir = path.dirname(this.filePath);
    fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
    const serialized: PersistedState = {
      sharedMeters: this.sharedMeters,
      tenants: Object.fromEntries(this.tenants.entries()),
      sessionToApiKey: Object.fromEntries(this.sessionToApiKey.entries()),
    };
    const tmpPath = `${this.filePath}.${process.pid}.${Date.now()}.tmp`;
    fs.writeFileSync(tmpPath, JSON.stringify(serialized, null, 2) + "\n", {
      encoding: "utf8",
      mode: 0o600,
    });
    fs.renameSync(tmpPath, this.filePath);
  }

  getTenantByApiKey(apiKey: string): TenantRecord | undefined {
    if (!apiKey || FORBIDDEN_KEYS.has(apiKey)) return undefined;
    return this.tenants.get(apiKey);
  }

  getTenantBySessionId(sessionId: string): TenantRecord | undefined {
    if (!sessionId || FORBIDDEN_KEYS.has(sessionId)) return undefined;
    const apiKey = this.sessionToApiKey.get(sessionId);
    if (!apiKey) return undefined;
    return this.tenants.get(apiKey);
  }

  putTenant(tenant: TenantRecord): void {
    if (FORBIDDEN_KEYS.has(tenant.apiKey)) {
      throw new Error("Invalid API key");
    }
    this.tenants.set(tenant.apiKey, tenant);
    this.save();
  }

  mapSession(sessionId: string, apiKey: string): void {
    if (FORBIDDEN_KEYS.has(sessionId) || FORBIDDEN_KEYS.has(apiKey)) return;
    this.sessionToApiKey.set(sessionId, apiKey);
    this.save();
  }
}
