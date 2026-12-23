/// <reference no-default-lib="true" />
/// <reference lib="esnext" />
/// <reference lib="webworker" />

// The shell-caching worker (docs/design.md §9, homelab rule 2.16, Harbor issue #115). One build's own files
// are precached and served cache-first so an installed launch paints without a network round trip; every
// data request goes to the network untouched, and nothing but the build's files is ever written to a cache.
//
// The shell is not one of Harbor's answers: it is the app's own build, the same bytes for every user and
// every library. Caching it is what keeps a slow tailnet from being thirty seconds of black screen; the
// library itself is never cached and still needs the round trip.
//
// SvelteKit 3 removed `$service-worker`: the build lists come from `$app/manifest`, the cache version from
// `$app/env`. The shell is the static fallback `index.html` at `/`, which is in neither list, so it is added
// by hand in `precachePaths`. The decisions live in `src/lib/shell.ts` where the node tests pin them.

import { self } from '$app/service-worker';
import { version } from '$app/env';
import { assets, immutable } from '$app/manifest';
import {
	SHELL,
	cacheName,
	fallbackCaches,
	precachePaths,
	route,
	staleCaches,
	type Route,
} from '../lib/shell.ts';

// Both build lists are relative to the base path. The app is served at the root (no base in vite.config.ts),
// so an absolute pathname is one leading slash in front.
const absolute = (path: string) => `/${path.replace(/^\/+/, '')}`;

const CACHE = cacheName(version);
const PRECACHE = precachePaths(
	immutable.map((asset) => absolute(asset.path)),
	assets.map((asset) => absolute(asset.path)),
);
const PRECACHED = new Set(PRECACHE);

self.addEventListener('install', (event) => {
	event.waitUntil(
		(async () => {
			const cache = await caches.open(CACHE);
			// addAll is atomic: if one file fails the install fails and the previous build stays in charge,
			// rather than a half-cached shell painting a patchwork of two releases.
			await cache.addAll(PRECACHE);
			// A new build takes over without waiting for every tab to close, so a release replaces the cache
			// on the next load instead of leaving an installed app on the build before it (homelab trap 23).
			await self.skipWaiting();
		})(),
	);
});

self.addEventListener('activate', (event) => {
	event.waitUntil(
		(async () => {
			const keys = await caches.keys();
			await Promise.all(staleCaches(keys, CACHE).map((key) => caches.delete(key)));
			// The first load after install is this same page: take it over now rather than after a reload.
			await self.clients.claim();
		})(),
	);
});

self.addEventListener('fetch', (event) => {
	const url = new URL(event.request.url);
	if (url.origin !== self.location.origin) return;
	const decision = route({
		method: event.request.method,
		pathname: url.pathname,
		navigate: event.request.mode === 'navigate',
		range: event.request.headers.has('range'),
		precached: PRECACHED,
	});
	if (decision === 'network') return;
	event.respondWith(fromCache(decision, event.request, url.pathname));
});

// Cache-first for the precache list and the shell. A miss — and every `previous` chunk, which this build's
// cache does not hold — looks in the previous build's cache before the network. Nothing from the network is
// ever written into a cache: only the build's own files belong there.
async function fromCache(
	decision: Exclude<Route, 'network'>,
	request: Request,
	pathname: string,
): Promise<Response> {
	const key = decision === 'shell' ? SHELL : pathname;
	if (decision !== 'previous') {
		const cache = await caches.open(CACHE);
		const hit = await cache.match(key);
		if (hit) return hit;
	}
	for (const name of fallbackCaches(await caches.keys(), CACHE)) {
		const older = await caches.open(name);
		const old = await older.match(key);
		if (old) return old;
	}
	return fetch(request);
}
