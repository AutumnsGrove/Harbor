// What the service worker precaches and which requests it may answer, kept out of the worker so a node test
// can pin both halves without a browser (homelab rule 2.16, Harbor issue #115).
//
// The rule is shell-only: one build's own files go into a cache named for that build and are served
// cache-first, so a Home Screen launch paints without a network round trip. Nothing else is cached, and
// every data path goes to the network untouched — every answer Harbor gives is a live round trip to the
// potato, and the shell is not one of those answers. Same shape as Glimmer's `src/lib/shell.ts`.

/** The fallback document every client-side route is served from, and the one file not in either build list. */
export const SHELL = '/';

/** Every cache this app owns shares this prefix, so activation drops only its own old versions. */
export const CACHE_PREFIX = 'harbor-shell-';

/** Where a request is answered from. `network` means the worker leaves the request alone. */
export type Route = 'shell' | 'asset' | 'network';

/** The cache for one build. A new build's version gives a new name, so its files never mix with the old. */
export function cacheName(version: string): string {
	return `${CACHE_PREFIX}${version}`;
}

/** Every absolute path one build precaches: the shell, the hashed files and the static files, once each. */
export function precachePaths(immutable: readonly string[], assets: readonly string[]): string[] {
	return [...new Set([SHELL, ...immutable, ...assets])];
}

/** Old cache names this build's activation should delete, leaving anything that is not ours alone. */
export function staleCaches(keys: readonly string[], current: string): string[] {
	return keys.filter((key) => key !== current && key.startsWith(CACHE_PREFIX));
}

export interface Ask {
	method: string;
	pathname: string;
	/** A document navigation, which lands on the shell however deep the route is. */
	navigate: boolean;
	/** A partial-content request; the cache only holds whole files. */
	range: boolean;
	precached: ReadonlySet<string>;
}

// The paths that are always data: the API and the health probe. They are refused here even if a later change
// puts one of them in the precache list by mistake.
const dataPrefixes = ['/api/'];
const dataPaths = new Set(['/api', '/healthz']);

export function route(ask: Ask): Route {
	if (ask.method !== 'GET') return 'network';
	if (ask.range) return 'network';
	if (dataPaths.has(ask.pathname) || dataPrefixes.some((p) => ask.pathname.startsWith(p))) {
		return 'network';
	}
	if (ask.navigate) return 'shell';
	if (ask.precached.has(ask.pathname)) return 'asset';
	return 'network';
}
