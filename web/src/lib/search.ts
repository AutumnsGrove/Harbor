import type { Item } from '#lib/api';

export type SearchResult = Item & { snippet?: string };

export type SearchResponse = {
	items: SearchResult[];
	next: string | null;
	hasMore: boolean;
	degraded?: boolean;
};

export type SearchFilters = {
	kinds?: string[];
	tags?: string[];
	sources?: string[];
	after?: string;
	before?: string;
	limit?: number;
	cursor?: string | null;
};

/** The query string for GET /api/search, with empty values left out. */
export function searchQueryString(q: string, filters: SearchFilters = {}): string {
	const params = new URLSearchParams();
	params.set('q', q.trim());
	for (const key of ['kinds', 'tags', 'sources'] as const) {
		const values = (filters[key] ?? []).map((v) => v.trim()).filter(Boolean);
		if (values.length > 0) params.set(key, values.join(','));
	}
	if (filters.after) params.set('after', filters.after);
	if (filters.before) params.set('before', filters.before);
	if (filters.limit) params.set('limit', String(filters.limit));
	if (filters.cursor) params.set('cursor', filters.cursor);
	return params.toString();
}

/** ISO date (YYYY-MM-DD) for "the last N days", in the user's local calendar. */
export function daysAgoDate(days: number, now: Date = new Date()): string {
	const d = new Date(now);
	d.setDate(d.getDate() - days);
	const pad = (n: number) => String(n).padStart(2, '0');
	return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

export async function fetchSearch(
	q: string,
	filters: SearchFilters = {},
	signal?: AbortSignal
): Promise<SearchResponse> {
	const response = await fetch(`/api/search?${searchQueryString(q, filters)}`, {
		credentials: 'same-origin',
		headers: { accept: 'application/json' },
		signal
	});
	if (!response.ok) {
		let message = `${response.status} ${response.statusText}`.trim();
		try {
			const body: unknown = await response.json();
			if (body && typeof body === 'object' && 'error' in body && typeof body.error === 'string') {
				message = body.error;
			}
		} catch {
			// not JSON; keep the status
		}
		throw new Error(message);
	}
	return (await response.json()) as SearchResponse;
}
