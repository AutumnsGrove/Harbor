// The hazard's count (plans/14-quiet-chrome.md): undismissed enrichment failures
// only. The button renders nothing when this is 0; Settings carries the always
// present row so the page is still reachable at zero.
import { api } from './api';

export const attention = $state({ total: 0, loaded: false });

export async function refreshAttention(): Promise<void> {
	try {
		const answer = await api.attention.list({ limit: 1 });
		attention.total = answer.total;
		attention.loaded = true;
	} catch {
		// The library itself is fine; the hazard is an optional warning.
	}
}
