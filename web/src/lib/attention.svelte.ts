// The hazard's count (plans/14-quiet-chrome.md): undismissed enrichment failures
// only. The button renders nothing when this is 0; Settings carries the always
// present row so the page is still reachable at zero.
import { api } from './api';

export const attention = $state({ total: 0, loaded: false });

// One opening of the app mounts Home and up to two hazard buttons, and each wants
// the count. Whoever mounts first asks; the rest use that answer.
const FRESH_MS = 5_000;
let askedAt = 0;
let asking = false;

export async function ensureAttention(): Promise<void> {
	if (asking || (attention.loaded && performance.now() - askedAt < FRESH_MS)) return;
	await refreshAttention();
}

// Always asks: for after a dismissal or a retry, and for the 30 s loop.
export async function refreshAttention(): Promise<void> {
	askedAt = performance.now();
	asking = true;
	try {
		const answer = await api.attention.list({ limit: 1 });
		attention.total = answer.total;
		attention.loaded = true;
	} catch {
		// The library itself is fine; the hazard is an optional warning.
	} finally {
		asking = false;
	}
}
