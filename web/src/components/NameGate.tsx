import { useEffect, useRef, useState } from "react";
import { ArrowRight, KeyRound, Loader2 } from "lucide-react";
import { createAccount, DEFAULT_SERVICE_URL } from "../lib/api";

/** Ask for a name, create an account. Shows an invite-code field if the API asks for one. */
export function NameForm({
  initialName = "",
  serviceUrl = DEFAULT_SERVICE_URL,
  title = "What should we call you?",
  onCreated,
  secondary,
}: {
  initialName?: string;
  serviceUrl?: string;
  title?: string;
  onCreated: (name: string, apiKey: string) => void;
  secondary?: (name: string, focus: () => void) => React.ReactNode;
}) {
  const [name, setName] = useState(initialName);
  const [invite, setInvite] = useState("");
  const [needInvite, setNeedInvite] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => inputRef.current?.focus(), []);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    const n = name.trim();
    if (!n) return;
    setBusy(true);
    setError(null);
    try {
      const acct = await createAccount(serviceUrl, { name: n, provisionToken: invite });
      onCreated(n, acct.apiKey);
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Could not create account.";
      if (/provision/i.test(msg)) {
        setNeedInvite(true);
        setError(invite ? "That invite code didn't work." : null);
      } else if (/rate/i.test(msg)) {
        setError("Too many sign-ups from this network. Try again in an hour.");
      } else {
        setError(msg);
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <form onSubmit={submit} className="try-form" data-testid="onboard-form">
      <h1 className="try-title">{title}</h1>
      <input
        ref={inputRef}
        className="try-input"
        placeholder="Your name"
        aria-label="Your name"
        autoComplete="name"
        value={name}
        maxLength={60}
        onChange={(e) => setName(e.target.value)}
      />
      {needInvite && (
        <label className="try-invite">
          <KeyRound size={14} />
          <input
            className="try-input try-input-sm"
            placeholder="Invite code"
            aria-label="Invite code"
            value={invite}
            onChange={(e) => setInvite(e.target.value)}
            autoFocus
          />
        </label>
      )}
      {needInvite && !error && <p className="try-hint">Accounts are invite-only for now.</p>}
      {error && (
        <p className="try-error" role="alert">
          {error}
        </p>
      )}
      <div className="try-actions">
        <button className="cta cta-primary" type="submit" disabled={!name.trim() || busy} data-testid="onboard-submit">
          {busy ? <Loader2 size={16} className="spin" /> : null}
          Create account <ArrowRight size={16} />
        </button>
        {secondary?.(name.trim(), () => inputRef.current?.focus())}
      </div>
    </form>
  );
}

/** Dashboard entry when nobody is signed in. */
export function NameGate({
  initialName,
  serviceUrl,
  onCreated,
  onDemo,
  onHaveKey,
}: {
  initialName: string;
  serviceUrl: string;
  onCreated: (name: string, apiKey: string) => void;
  onDemo: () => void;
  onHaveKey: () => void;
}) {
  return (
    <div className="gate" data-testid="dashboard-gate">
      <NameForm
        initialName={initialName}
        serviceUrl={serviceUrl}
        title={initialName ? `Welcome back, ${initialName.split(" ")[0]}.` : "Who's climbing?"}
        onCreated={onCreated}
        secondary={() => (
          <>
            <button type="button" className="cta cta-link" onClick={onHaveKey}>
              I have a key
            </button>
            <button type="button" className="cta cta-link" onClick={onDemo} data-testid="gate-demo">
              Explore demo
            </button>
          </>
        )}
      />
    </div>
  );
}
