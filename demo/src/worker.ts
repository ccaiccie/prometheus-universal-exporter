// The demo Worker (docs/DEMO.md). It serves the demo's page, and the
// recorded pages of the Target Allocator and the two exporters with their
// times moved to now. It has no backend.

import { handle } from "./handler";

interface Env {
  ASSETS: Fetcher;
}

export default {
  fetch(request: Request, env: Env): Promise<Response> {
    const origin = new URL(request.url).origin;
    return handle(request, {
      asset: (path) => env.ASSETS.fetch(new Request(origin + path)),
      now: () => Date.now(),
    });
  },
} satisfies ExportedHandler<Env>;
