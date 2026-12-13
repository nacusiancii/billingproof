import type {
  BudgetView,
  CreateAccountResponse,
  HealthResponse,
  StoredRun,
  TopUpResponse,
} from "./types";

export const DEFAULT_SERVICE_URL = "https://billingproof-service-development.up.railway.app";

function normalizeBase(url: string): string {
  return url.trim().replace(/\/+$/, "") || DEFAULT_SERVICE_URL;
}

async function parseJsonOrThrow<T>(res: Response): Promise<T> {
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      throw new Error(`HTTP ${res.status}: ${text.slice(0, 140)}`);
    }
  }
  if (!res.ok) {
    const errObj = (data ?? {}) as { message?: string; error?: string };
    throw new Error(errObj.message || errObj.error || `HTTP ${res.status}`);
  }
  return data as T;
}

export async function fetchHealth(serviceUrl: string): Promise<HealthResponse> {
  const res = await fetch(`${normalizeBase(serviceUrl)}/health`, {
    method: "GET",
    headers: { Accept: "application/json" },
  });
  return parseJsonOrThrow<HealthResponse>(res);
}

export async function fetchBudget(serviceUrl: string, apiKey: string): Promise<BudgetView> {
  const res = await fetch(`${normalizeBase(serviceUrl)}/v1/budget`, {
    method: "GET",
    headers: {
      Accept: "application/json",
      "X-API-Key": apiKey.trim(),
    },
  });
  return parseJsonOrThrow<BudgetView>(res);
}

export async function fetchRuns(serviceUrl: string, apiKey: string): Promise<StoredRun[]> {
  const res = await fetch(`${normalizeBase(serviceUrl)}/v1/runs`, {
    method: "GET",
    headers: {
      Accept: "application/json",
      "X-API-Key": apiKey.trim(),
    },
  });
  const data = await parseJsonOrThrow<{ runs: StoredRun[] }>(res);
  return data.runs ?? [];
}

export async function createAccount(
  serviceUrl: string,
  opts: { name?: string; email?: string; provisionToken?: string }
): Promise<CreateAccountResponse> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    Accept: "application/json",
  };
  if (opts.provisionToken?.trim()) {
    headers["X-Provision-Token"] = opts.provisionToken.trim();
  }
  const res = await fetch(`${normalizeBase(serviceUrl)}/v1/accounts`, {
    method: "POST",
    headers,
    body: JSON.stringify({
      name: opts.name?.trim() || undefined,
      email: opts.email?.trim() || undefined,
    }),
  });
  return parseJsonOrThrow<CreateAccountResponse>(res);
}

export async function createTopUp(serviceUrl: string, apiKey: string): Promise<TopUpResponse> {
  const res = await fetch(`${normalizeBase(serviceUrl)}/v1/topup`, {
    method: "POST",
    headers: {
      Accept: "application/json",
      "X-API-Key": apiKey.trim(),
    },
  });
  return parseJsonOrThrow<TopUpResponse>(res);
}

export async function confirmTopUp(
  serviceUrl: string,
  apiKey: string,
  sessionId: string
): Promise<{ creditedCents: number; transitionsAdded: number; budget: BudgetView }> {
  const res = await fetch(`${normalizeBase(serviceUrl)}/v1/topup/confirm`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Accept: "application/json",
      "X-API-Key": apiKey.trim(),
    },
    body: JSON.stringify({ sessionId: sessionId.trim() }),
  });
  return parseJsonOrThrow(res);
}
