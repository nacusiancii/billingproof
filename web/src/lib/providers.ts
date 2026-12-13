export type ProviderStatus = "live" | "planned";

export interface IntegrationSpec {
  id: "stripe" | "paddle" | "hubspot";
  shortName: string;
  name: string;
  role: string;
  status: ProviderStatus;
  shortStatus: string;
  statusLabel: string;
  coverage: string;
  summary: string;
  proxyEnv: string;
  signatureOrProtocol: string;
  events: string[];
  driverSnippet: string;
}

export const INTEGRATIONS: IntegrationSpec[] = [
  {
    id: "stripe",
    shortName: "Stripe",
    name: "Stripe",
    role: "Payment Provider",
    status: "live",
    shortStatus: "Live",
    statusLabel: "Live",
    coverage: "Subscriptions (6) + one-time checkout (4) · 100 pts",
    summary:
      "Full chaos verification for Stripe webhooks, credit grants, revocation, atomic metered overages, and out-of-order convergence, plus a one-time-checkout profile for hosted invoices and Checkout payments (client price tampering, webhook-gated fulfillment, replay idempotency).",
    proxyEnv: "STRIPE_API_BASE=http://127.0.0.1:4299",
    signatureOrProtocol: "Stripe-Signature (t=...,v1=HMAC-SHA256)",
    events: [
      "checkout.session.completed",
      "invoice.paid",
      "customer.subscription.updated",
      "customer.subscription.deleted",
    ],
    driverSnippet: `{
  "provider": "stripe", // default when omitted
  "webhookUrl": "{{baseUrl}}/webhooks/stripe",
  "webhookSecret": "\${STRIPE_WEBHOOK_SECRET}"
}`,
  },
  {
    id: "paddle",
    shortName: "Paddle",
    name: "Paddle (Billing v2)",
    role: "Payment Provider · Billing v2",
    status: "planned",
    shortStatus: "Planned",
    statusLabel: "Planned · Phase 2",
    coverage: "6/6 invariant parity",
    summary:
      "Same 6 billing invariants mapped to Paddle Billing v2 webhooks and a local canonical-state shadow proxy — zero live Paddle keys required.",
    proxyEnv: "PADDLE_API_BASE=http://127.0.0.1:4299",
    signatureOrProtocol: "Paddle-Signature (ts=...;h1=HMAC-SHA256)",
    events: [
      "transaction.completed",
      "subscription.activated",
      "subscription.updated",
      "subscription.canceled",
    ],
    driverSnippet: `// Planned driver schema (Phase 2)
{
  "provider": "paddle",
  "webhookUrl": "{{baseUrl}}/webhooks/paddle",
  "webhookSecret": "\${PADDLE_WEBHOOK_SECRET}"
}`,
  },
  {
    id: "hubspot",
    shortName: "HubSpot",
    name: "HubSpot CRM Sync",
    role: "CRM Sync Drift Connector",
    status: "planned",
    shortStatus: "Planned",
    statusLabel: "Planned · Phase 3",
    coverage: "+INV-CRM-SYNC",
    summary:
      "Verifies payment ↔ HubSpot CRM sync under webhook chaos: catches duplicate deals, zombie active stages, and missed churn updates locally.",
    proxyEnv: "HUBSPOT_API_BASE=http://127.0.0.1:4299",
    signatureOrProtocol: "CRM v3 shadow proxy (/crm/v3/objects/{contacts,deals,subscriptions})",
    events: [
      "Contact lifecycle & plan sync",
      "Deal deduplication on retries",
      "Cancellation stage propagation",
    ],
    driverSnippet: `// Planned connector config (Phase 3)
{
  "provider": "stripe",
  "connectors": {
    "hubspot": {
      "assertLifecycleOnCancel": "churned",
      "dedupeDeals": true
    }
  }
}`,
  },
];
