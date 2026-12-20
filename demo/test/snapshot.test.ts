import { describe, expect, it } from "vitest";
import { detokenize, frameAt, instanceOf, requestKey, tokenize } from "../src/snapshot";

describe("requestKey", () => {
  it("sorts the query and leaves out ?refresh=", async () => {
    const a = await requestKey("GET", new URL("http://x/exporter-1/static-targets/status?refresh=5s&format=fragment&a=1"), "");
    const b = await requestKey("GET", new URL("http://x/exporter-1/static-targets/status?a=1&format=fragment"), "");
    expect(a).toBe(b);
    expect(a).toBe("GET /exporter-1/static-targets/status?a=1&format=fragment");
  });
  it("adds a hash of the body", async () => {
    const a = await requestKey("POST", new URL("http://x/exporter-1/debug/run"), '{"mode":"paste"}');
    const b = await requestKey("POST", new URL("http://x/exporter-1/debug/run"), '{"mode":"fetch"}');
    expect(a).toMatch(/^POST \/exporter-1\/debug\/run #[0-9a-f]{16}$/);
    expect(a).not.toBe(b);
  });
});

describe("instanceOf", () => {
  it("finds the instance and the rest of the path", () => {
    expect(instanceOf("/exporter-2/collectors")).toMatchObject({ instance: { id: "exporter-2" }, rest: "/collectors" });
    expect(instanceOf("/allocator")).toMatchObject({ instance: { id: "allocator" }, rest: "/" });
    expect(instanceOf("/allocatorx/")).toBeUndefined();
    expect(instanceOf("/")).toBeUndefined();
  });
});

describe("tokens", () => {
  const at = Date.parse("2026-12-20T19:20:30Z");
  it("moves the times to now and keeps their form", () => {
    const text = 'datetime="2026-12-20T19:20:25Z" x="2026-12-20T19:20:31.250Z" old="2020-01-01T00:00:00Z"';
    const t = tokenize(text, at);
    expect(t).toBe('datetime="@@T-5000@@" x="@@F1250@@" old="2020-01-01T00:00:00Z"');
    const now = Date.parse("2027-01-01T00:00:00Z");
    expect(detokenize(t, now, "https://demo")).toBe('datetime="2026-12-31T23:59:55Z" x="2027-01-01T00:00:01.250Z" old="2020-01-01T00:00:00Z"');
  });
  it("puts the demo's paths in place of the instances' addresses", () => {
    const t = tokenize('<a href="http://127.0.0.1:8090/?member=exporter-1">at http://127.0.0.1:8182</a>', at);
    expect(detokenize(t, at, "https://pue.example")).toBe('<a href="https://pue.example/allocator/?member=exporter-1">at https://pue.example/exporter-2</a>');
  });
});

describe("frameAt", () => {
  it("plays the frames in a loop", () => {
    const files = ["a", "b", "c"];
    expect(frameAt(files, 0, 5000)).toBe("a");
    expect(frameAt(files, 5000, 5000)).toBe("b");
    expect(frameAt(files, 15000, 5000)).toBe("a");
  });
});
