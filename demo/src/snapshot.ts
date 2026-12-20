// The recorded answers of the demo (docs/DEMO.md). The recorder
// (record/record.ts) writes each answer with its times as tokens relative to
// the moment it got the answer, and the addresses of the three instances as
// tokens of the demo's own paths. The Worker replaces the tokens, so the
// times are now and the links stay on the demo.

/** An instance of the demo: its path on the demo, and where CI runs it. */
export interface Instance {
  id: string;
  /** The name on the demo's top bar, and the shorter one on a phone. */
  label: string;
  short: string;
  /** Where the recorder reaches the instance. */
  origin: string;
}

export const INSTANCES: readonly Instance[] = [
  { id: "allocator", label: "Target Allocator", short: "Target Allocator", origin: "http://127.0.0.1:8090" },
  { id: "exporter-1", label: "Exporter 1", short: "Exporter 1", origin: "http://127.0.0.1:8181" },
  { id: "exporter-2", label: "Exporter 2", short: "Exporter 2", origin: "http://127.0.0.1:8182" },
];

/** The instance whose demo path starts pathname, with the rest of the path. */
export function instanceOf(pathname: string): { instance: Instance; rest: string } | undefined {
  for (const instance of INSTANCES) {
    const base = "/" + instance.id;
    if (pathname === base || pathname.startsWith(base + "/")) {
      return { instance, rest: pathname.slice(base.length) || "/" };
    }
  }
  return undefined;
}

// Query parameters that do not change an answer. ?refresh= only sets the
// auto-refresh of a page, which the page's script runs itself.
const IGNORED = new Set(["refresh"]);

/** The key of a request: method, path, sorted query, and a hash of the body. */
export async function requestKey(method: string, url: URL, body: string): Promise<string> {
  const q = [...url.searchParams.entries()]
    .filter(([k]) => !IGNORED.has(k))
    .sort(([a, av], [b, bv]) => (a < b ? -1 : a > b ? 1 : av < bv ? -1 : av > bv ? 1 : 0));
  const query = new URLSearchParams(q).toString();
  let key = `${method} ${url.pathname}${query ? "?" + query : ""}`;
  if (body !== "") {
    key += " #" + (await sha256(body)).slice(0, 16);
  }
  return key;
}

export async function sha256(text: string): Promise<string> {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
  return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

/** One recorded request: its answer files, one per frame. */
export interface Route {
  files: string[];
  status: number;
  type: string;
}

/** What the recorder writes for the Worker. */
export interface Manifest {
  /** How long one frame lasts. The frames of a route play in a loop. */
  frameMs: number;
  /** When the recording was made, as an ISO 8601 time. */
  recorded: string;
  routes: Record<string, Route>;
}

/** The file of the frame that plays at the time now. */
export function frameAt(files: readonly string[], now: number, frameMs: number): string | undefined {
  return files[Math.floor(now / frameMs) % files.length];
}

// --- tokens ---
// @@T<ms>@@   an ISO 8601 time in whole seconds, UTC
// @@F<ms>@@   an ISO 8601 time with a fraction, UTC
// @@O@@       the origin of the demo, so links to another instance stay on it
// <ms> is the offset from the time the answer was recorded, in milliseconds.

const ISO = /\b(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(\.\d+)?Z/g;
const DAY_MS = 86_400_000;

/**
 * Replaces the times near recordedAt and the origins of the instances in an
 * answer with tokens. An origin becomes the demo's path of its instance.
 */
export function tokenize(text: string, recordedAt: number): string {
  let out = text.replace(ISO, (match: string, _s: string, fraction: string | undefined) => {
    const ms = Date.parse(match);
    if (Number.isNaN(ms) || Math.abs(ms - recordedAt) > 30 * DAY_MS) {
      return match;
    }
    return `@@${fraction ? "F" : "T"}${ms - recordedAt}@@`;
  });
  for (const instance of INSTANCES) {
    out = out.split(instance.origin).join("@@O@@/" + instance.id);
  }
  return out;
}

const TOKEN = /@@([TF])(-?\d+)@@/g;

/** Replaces the tokens of a recorded answer: times relative to now, the demo's origin. */
export function detokenize(text: string, now: number, origin: string): string {
  return text
    .replace(TOKEN, (_m, kind: string, off: string) => {
      const iso = new Date(now + Number(off)).toISOString();
      return kind === "F" ? iso : iso.replace(/\.\d+Z$/, "Z");
    })
    .split("@@O@@")
    .join(origin);
}
