/** Who is using this browser: a name, and an API key once they have an account. */
export interface Session {
  name: string;
  apiKey: string;
}

const NAME = "bp_name";
const KEY = "bp_api_key";

function read(k: string): string {
  try {
    return localStorage.getItem(k) || sessionStorage.getItem(k) || "";
  } catch {
    return "";
  }
}

function write(k: string, v: string) {
  try {
    if (v) localStorage.setItem(k, v);
    else localStorage.removeItem(k);
    sessionStorage.removeItem(k);
  } catch {
    /* storage blocked: session lives in memory only */
  }
}

export function loadSession(): Session {
  return { name: read(NAME), apiKey: read(KEY) };
}

export function saveSession(s: Partial<Session>): Session {
  if (s.name !== undefined) write(NAME, s.name.trim());
  if (s.apiKey !== undefined) write(KEY, s.apiKey.trim());
  window.dispatchEvent(new Event("bp-session"));
  return loadSession();
}

export function clearSession(): Session {
  return saveSession({ name: "", apiKey: "" });
}

export const INSTALL_URL = "https://github.com/nacusiancii/billingproof/releases/latest/download/install.sh";

/** Single-quote a value for POSIX sh. */
function shq(v: string): string {
  return `'${v.replace(/'/g, `'\\''`)}'`;
}

/** The one-line install, personalised with the user's name and key when we have them. */
export function installCommand(s: Partial<Session>, opts: { revealKey?: boolean } = {}): string {
  const env: string[] = [];
  if (s.name?.trim()) env.push(`BILLINGPROOF_NAME=${shq(s.name.trim())}`);
  if (s.apiKey?.trim()) {
    const k = s.apiKey.trim();
    env.push(`BILLINGPROOF_API_KEY=${opts.revealKey === false ? `${k.slice(0, 11)}••••••` : k}`);
  }
  return `curl -fsSL ${INSTALL_URL} | ${env.length ? env.join(" ") + " " : ""}sh`;
}
