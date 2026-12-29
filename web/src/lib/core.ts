// The bundled UI talks to one core per window lifetime. A change reloads the
// window so no cached data, mutations or event streams follow it across cores.
export const desktop = document.documentElement.dataset.desktop === "1";
export const defaultAddress = "http://127.0.0.1:7788";
export const apiVersion = 1;
const storageKey = "agent-hub.core";
// In a browser on another machine (a phone over Tailscale), the page comes
// from the core itself and only the access key needs keeping.
const browserKey = "agent-hub.key";
export const homeScreen =
  matchMedia("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone;
export const secureBrowser = !desktop && location.protocol === "https:" && window.isSecureContext;

export type Core = { address: string; key: string };
export type CoreVersion = { api: number; version: string };
export type CoreAccess = { addr: string; remote: boolean; local?: boolean };

export function parseCore(address: string, key: string): Core {
  let url: URL;
  try {
    url = new URL(address.trim());
  } catch {
    throw new Error("Enter the full core address, including http:// or https://.");
  }
  if (
    !["http:", "https:"].includes(url.protocol) ||
    url.username ||
    url.password ||
    url.pathname !== "/" ||
    url.search ||
    url.hash
  ) {
    throw new Error("Enter an HTTP or HTTPS address with no path, user name or query.");
  }
  return { address: url.origin, key: key.trim() };
}

// Clear the credential before routing, including in browsers that can't
// store a key. Only persist it after the normal connection check succeeds.
function phoneKey() {
  if (!location.hash.startsWith("#key=")) return "";
  const value = new URLSearchParams(location.hash.slice(1)).get("key") ?? "";
  const setup = secureBrowser && !homeScreen && location.pathname === "/" && !location.search;
  history.replaceState(history.state, "", setup ? "/settings/access" : location.pathname + location.search);
  if (desktop || ["localhost", "127.0.0.1", "[::1]"].includes(location.hostname)) return "";
  return /^[A-Za-z0-9_-]{1,256}$/.test(value) ? value : "";
}

const scanned = phoneKey();

export function rememberPhoneKey() {
  if (scanned || redeemed) localStorage.setItem(browserKey, core.key);
}

function loadCore(): Core {
  if (!desktop) return { address: "", key: scanned || localStorage.getItem(browserKey) || "" };
  try {
    const saved = localStorage.getItem(storageKey);
    if (saved) {
      const { address, key } = JSON.parse(saved);
      return parseCore(address, key);
    }
  } catch {
    // Invalid settings must not prevent the connection screen from opening.
  }
  return { address: defaultAddress, key: "" };
}

export const core = loadCore();

const pairRequest: RequestInit = {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: "{}",
  redirect: "error",
  cache: "no-store",
};

export async function preparePhone() {
  const result = await coreFetch("/api/pair", { ...pairRequest, signal: AbortSignal.timeout(7000) });
  if (result.status !== 204) throw new Error("Pairing unavailable");
}

// React may mount twice. Consume the cookie once per app launch and keep
// the result only after checkCore has confirmed that it works.
let redeemed: Promise<void> | undefined;
export function redeemPhone() {
  if (!secureBrowser || !homeScreen || core.key) return;
  return (redeemed ??= fetch("/api/pair/redeem", { ...pairRequest, signal: AbortSignal.timeout(7000) })
    .then(async (res) => {
      if (!res.ok) return;
      const { key } = await res.json();
      if (typeof key === "string" && /^[A-Za-z0-9_-]{1,256}$/.test(key)) core.key = key;
    })
    .catch(() => {
      // An old installation or expired cookie can still use the key form.
    }));
}

export function switchCore(next: Core) {
  if (desktop) localStorage.setItem(storageKey, JSON.stringify(next));
  else if (next.key) localStorage.setItem(browserKey, next.key);
  else localStorage.removeItem(browserKey);
  window.location.replace(desktop ? "/" : location.pathname + location.search);
}

export function coreFetch(path: string, init?: RequestInit, target = core) {
  if (!desktop && !target.key) return fetch(path, init);
  const headers = new Headers(init?.headers);
  if (target.key) headers.set("Authorization", "Bearer " + target.key);
  if (!desktop) return fetch(path, { ...init, headers });
  return fetch(target.address + path, { ...init, headers, redirect: "error", cache: "no-store" });
}

// Only for core-owned paths. Never put credentials into a URL.
export function streamURL(path: string) {
  return desktop ? core.address + path : path;
}

export class CoreUnreachable extends Error {}

export async function checkCore(target: Core, controller: AbortController, timeout = 7000): Promise<CoreVersion> {
  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeout);
  try {
    const get = async (path: string) => {
      const response = await coreFetch(path, { signal: controller.signal }, target);
      if (response.status === 401)
        throw new Error("The core requires a valid access key. Check the key and try again.");
      if (!response.ok)
        throw new Error(`The core returned HTTP ${response.status}. Check the address and core version.`);
      return response.json();
    };
    const version = await get("/api/version");
    if (typeof version?.version !== "string" || !Number.isInteger(version.api)) {
      throw new Error("This address did not return an agent-hub version. Check the core address.");
    }
    // Confirm this core also serves the access API before saving the connection.
    const access = await get("/api/access");
    if (typeof access?.remote !== "boolean") throw new Error("Check that this address runs an agent-hub core.");
    return version;
  } catch (error) {
    if (error instanceof SyntaxError)
      throw new Error("This address did not return agent-hub data. Check the core address.");
    if (timedOut || error instanceof TypeError) {
      throw new CoreUnreachable("Couldn’t reach the core. Check that it’s running and the address is correct.");
    }
    throw error;
  } finally {
    clearTimeout(timer);
  }
}
