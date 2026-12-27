// Harbor's half of the shell cache rule (homelab docs/project-start.md §2.16, Harbor issue #115): its cache
// prefix and the paths that are always data. Everything else — the precache list, the fetch decision, the
// build key, the worker itself — is the house package, `@autumnsgrove/shell`, and `pwa.test.ts` runs that
// package's conformance kit against this policy, so every app is held to the same cases.
//
// The rule is shell-only: the shell is the app's own build, the same bytes for every user and every library.
// Caching it is what keeps a slow tailnet from being thirty seconds of black screen; the library itself is
// never cached and still needs its live round trip to the potato.
//
// The conformance kit is deliberately NOT imported here: the worker entry imports this file, and the kit is
// test code — importing it here would ship it inside service-worker.js.

import type { Policy } from '@autumnsgrove/shell';

/** Every cache Harbor owns starts with this, so activation drops only its own old versions. */
export const policy: Policy = {
	cachePrefix: 'harbor-shell-',
	dataPaths: ['/api', '/healthz']
};
