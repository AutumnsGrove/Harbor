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

/**
 * Where a request is answered from. `network` means the worker leaves the request alone.
 *
 * `previous` is a hashed chunk that is not in this build's precache list: it can only be a chunk a page still
 * open on the previous build is asking for, so the worker looks in the kept previous cache and sends it to the
 * network only if it is not there.
 */
export type Route = 'shell' | 'asset' | 'previous' | 'network';

/** The cache for one build. A new build's version gives a new name, so its files never mix with the old. */
export function cacheName(version: string): string {
	return `${CACHE_PREFIX}${version}`;
}

/** Every absolute path one build precaches: the shell, the hashed files and the static files, once each. */
export function precachePaths(immutable: readonly string[], assets: readonly string[]): string[] {
	return [...new Set([SHELL, ...immutable, ...assets])];
}

/**
 * Cache names this build's activation should delete.
 *
 * The newest previous build's cache is kept, not deleted: a page that is still open from the build before
 * this one lazily imports its own hashed chunks, and those files are not in this build's cache — deleting
 * the old cache out from under it turns that import into a 404 until the page reloads. `keys` is in
 * creation order (CacheStorage guarantees it), so the last other shell cache is the previous build's and
 * anything older than that is dropped. `fallbackCaches` is what serves those old chunks.
 */
export function staleCaches(keys: readonly string[], current: string): string[] {
	const ours = keys.filter((key) => key !== current && key.startsWith(CACHE_PREFIX));
	return ours.slice(0, Math.max(0, ours.length - 1));
}

/** The other shell caches a miss may be answered from: the previous build's, newest first. */
export function fallbackCaches(keys: readonly string[], current: string): string[] {
	return keys.filter((key) => key !== current && key.startsWith(CACHE_PREFIX)).reverse();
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

// Where the build's content-hashed files live. A path here that is not in this build's list is a chunk from
// the previous build, which an open page from that build can still ask for.
const IMMUTABLE_PREFIX = '/_app/immutable/';

export function route(ask: Ask): Route {
	if (ask.method !== 'GET') return 'network';
	if (ask.range) return 'network';
	if (dataPaths.has(ask.pathname) || dataPrefixes.some((p) => ask.pathname.startsWith(p))) {
		return 'network';
	}
	if (ask.navigate) return 'shell';
	if (ask.precached.has(ask.pathname)) return 'asset';
	if (ask.pathname.startsWith(IMMUTABLE_PREFIX)) return 'previous';
	return 'network';
}
