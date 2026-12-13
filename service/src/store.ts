import fs from "node:fs";
import path from "node:path";
import type { ServiceState, TenantRecord } from "./types.js";

function createEmptyState(): ServiceState {
  return {
    sharedMeters: {
      transitionMeterId: null,
      transitionMeterEventName: "bp_chaos_transition",
      defectMeterId: null,
      defectMeterEventName: "bp_defect_caught",
    },
    tenants: {},
    sessionToApiKey: {},
  };
}

export class ServiceStore {
  private readonly filePath: string | null;
  private state: ServiceState;

  constructor(dataFile?: string | null) {
    if (!dataFile || dataFile === ":memory:" || dataFile === "memory") {
      this.filePath = null;
      this.state = createEmptyState();
      return;
    }
    this.filePath = path.resolve(dataFile);
    this.state = this.load() ?? createEmptyState();
  }

  private load(): ServiceState | null {
    if (!this.filePath || !fs.existsSync(this.filePath)) return null;
    try {
      const parsed = JSON.parse(fs.readFileSync(this.filePath, "utf8")) as Partial<ServiceState>;
      const base = createEmptyState();
      return {
        sharedMeters: { ...base.sharedMeters, ...(parsed.sharedMeters ?? {}) },
        tenants: parsed.tenants ?? {},
        sessionToApiKey: parsed.sessionToApiKey ?? {},
      };
    } catch {
      return null;
    }
  }

  save(): void {
    if (!this.filePath) return;
    fs.mkdirSync(path.dirname(this.filePath), { recursive: true });
    fs.writeFileSync(this.filePath, JSON.stringify(this.state, null, 2) + "\n", "utf8");
  }

  getState(): ServiceState {
    return this.state;
  }

  getTenantByApiKey(apiKey: string): TenantRecord | undefined {
    return this.state.tenants[apiKey];
  }

  getTenantBySessionId(sessionId: string): TenantRecord | undefined {
    const apiKey = this.state.sessionToApiKey[sessionId];
    if (!apiKey) return undefined;
    return this.state.tenants[apiKey];
  }

  putTenant(tenant: TenantRecord): void {
    this.state.tenants[tenant.apiKey] = tenant;
    this.save();
  }

  mapSession(sessionId: string, apiKey: string): void {
    this.state.sessionToApiKey[sessionId] = apiKey;
    this.save();
  }
}
