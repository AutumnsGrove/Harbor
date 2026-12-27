// The typed client for the Go API. Every non-2xx response becomes an ApiError,
// because the shell has to distinguish "you are not allowed" from "the server is
// broken" instead of showing whichever one the browser guessed.

export class ApiError extends Error {
	readonly status: number;

	constructor(status: number, message: string) {
		super(message);
		this.name = 'ApiError';
		this.status = status;
	}
}

export function isApiError(error: unknown): error is ApiError {
	return error instanceof ApiError;
}

export type VersionResponse = {
	version: string;
	deployment: string;
};

/** The counts-only contract in docs/meridian.md; the home page reads items_total. */
export type VectorCacheStatus = {
	vectors: number;
	dims: number;
	model: string;
	embedder: boolean;
};

export type StatusResponse = {
	status: string;
	version: string;
	uptimeSeconds: number;
	items_total: number;
	queue_depth: number;
	failed: number;
	saved_this_week: number;
	/** Undismissed failures only; `failed` counts every failed row. */
	needs_attention: number;
	mirror_pending: number;
	disk_used_pct?: number;
	/** Configured storage guardrail threshold (HARBOR_DISK_WARN_PCT, default 85). */
	disk_warn_pct: number;
	last_backup: string | null;
	last_backup_bytes?: number;
	last_link_check: string | null;
	next_maintenance: string;
	poll_configured: boolean;
	last_poll: string | null;
	last_poll_ok: string | null;
	next_poll?: string;
	poll_error?: string;
	vector_cache: VectorCacheStatus;
};

export type AvailableResponse = {
	available: boolean;
	digest?: string;
	version?: string;
};

/** One row of the per-surface or per-model split (issue #52). */
export type UsageGroup = {
	key: string;
	calls: number;
	promptTokens: number;
	completionTokens: number;
	usd: number;
};

export type UsageDay = {
	/** YYYY-MM-DD, UTC. */
	day: string;
	calls: number;
	usd: number;
};

/**
 * Settings → AI usage. `budgetUsd` is the denominator for the month bar, so the
 * panel never hardcodes it, and `backlogItems` lets it estimate what is left to
 * spend before the money is spent.
 */
export type UsageResponse = {
	month: string;
	monthToDateUsd: number;
	totalUsd: number;
	calls: number;
	bySurface: UsageGroup[];
	byModel: UsageGroup[];
	byDay: UsageDay[];
	avgCostPerItem: number;
	itemsWithUsage: number;
	days: number;
	backlogItems: number;
	budgetUsd: number;
};

export type UpdateStatusResponse = {
	status: string;
	version?: string;
	at?: string;
};

/** Both update endpoints answer 202 with the action they accepted. */
export type UpdateActionResponse = {
	status: string;
};

/** A video's caption outcome and, when it is ok, the stored text. */
export type TranscriptResponse = {
	state: '' | 'ok' | 'unavailable' | 'error' | 'too_large';
	lang?: string;
	text?: string;
};

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
	const response = await fetch(path, {
		credentials: 'same-origin',
		...init,
		headers: { accept: 'application/json', ...init.headers }
	});

	if (!response.ok) {
		let message = `${response.status} ${response.statusText}`.trim();
		try {
			const body: unknown = await response.json();
			if (body && typeof body === 'object' && 'error' in body && typeof body.error === 'string') {
				message = body.error;
			}
		} catch {
			// Not JSON (a proxy error page, a truncated response). Keep the status.
		}
		throw new ApiError(response.status, message);
	}

	// 204 is a success with nothing to decode (delete, and later some admin
	// actions); `undefined as T` is the honest answer.
	if (response.status === 204) {
		return undefined as T;
	}

	return (await response.json()) as T;
}

/** A JSON body with the method, so every write goes through the same path. */
function jsonRequest(method: 'POST' | 'PATCH' | 'PUT', body: unknown): RequestInit {
	return {
		method,
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify(body)
	};
}

/**
 * The twelve kinds, in design.md §6 order. The item page shows the name; the
 * enum is what the API carries.
 */
export type ItemKind =
	| 'article'
	| 'product'
	| 'book'
	| 'recipe'
	| 'video'
	| 'tweet'
	| 'note'
	| 'image'
	| 'paper'
	| 'podcast'
	| 'place'
	| 'movie';

export type ItemSource = 'app' | 'telegram' | 'shortcut' | 'quick' | 'share' | 'import';
export type ItemState = 'queued' | 'enriching' | 'ready' | 'failed';

/**
 * details_json, parsed: curated schema.org fields from extract/jsonld.go. Every
 * field is optional because a page without JSON-LD, or an item enrichment has
 * not reached yet, has none — the layout hides a row rather than show a blank.
 */
export type ItemDetails = {
	type?: string;
	name?: string;
	description?: string;
	url?: string;
	image?: string;
	author?: string[];
	published?: string;
	updated?: string;
	/* Recipe */
	ingredients?: string[];
	instructions?: string[];
	prepTime?: string;
	cookTime?: string;
	totalTime?: string;
	yield?: string;
	cuisine?: string;
	category?: string;
	/* Product */
	brand?: string;
	offers?: { price?: string; currency?: string; availability?: string; url?: string };
	rating?: { value?: number; best?: number; count?: number };
	/* Place */
	address?: {
		streetAddress?: string;
		addressLocality?: string;
		addressRegion?: string;
		postalCode?: string;
		addressCountry?: string;
	};
	telephone?: string;
	openingHours?: string[];
	/* VideoObject */
	duration?: string;
	embedUrl?: string;
	thumbnailUrl?: string;
	uploadDate?: string;
	/* ScholarlyArticle */
	abstract?: string;
	/* Article family */
	section?: string;
	/* Book */
	isbn?: string;
	pages?: number;
	publisher?: string;
	genre?: string[];
	/* Movie */
	director?: string[];
};

/** One uploaded picture attached to an item (plans/17). */
export type MediaItem = {
	id: string;
	kind: 'image' | 'pdf' | 'file';
	filename: string;
	contentType: string;
	bytes: number;
	sha256: string;
	width?: number;
	height?: number;
	/** The original bytes. */
	url: string;
	/** A bounded JPEG preview; falls back to the original if none exists. */
	thumbUrl: string;
	createdAt: string;
};

export type Item = {
	id: string;
	url: string | null;
	urlOriginal: string;
	title: string;
	note: string;
	summary: string;
	kind: ItemKind;
	kindSource: string;
	source: ItemSource;
	state: ItemState;
	/** Present when the item is failing enrichment. */
	attempts?: number;
	lastError?: string;
	/**
	 * Filed without its page, which is not a failure (issue #76): the site
	 * refused this client, so the card says so instead of "couldn't read this".
	 */
	walled?: boolean;
	/** Only sent when it is news: `dead` when the page is gone, `error` when a check could not tell. */
	linkStatus?: 'dead' | 'error';
	/** The classifier's paywall flag: an amber badge like dead links, never an error. */
	paywalled?: boolean;
	/**
	 * A document that was read and had nothing to read in it — a scan with no
	 * text layer, or a file that would not open (issue #74). A badge, never a
	 * failure: OCR is issue #99.
	 */
	noText?: boolean;
	/** Over the body cap: 40 MB for a document, 5 MB for a page (issue #74). */
	tooLarge?: boolean;
	/** Filled for one item; absent in a list so the grid stays one query. */
	tags?: string[];
	/** Who attached each tag (ai|manual) — one item only, like tags. */
	tagSources?: Record<string, string>;
	/** details_json, filled for one item; the per-kind layout is built on it. */
	details?: ItemDetails;
	/** Uploaded pictures attached to this item; one item only, like Tags. */
	media?: MediaItem[];
	/** A local uploaded image item (image.v1): no page or text to re-read. */
	localImage?: boolean;
	/** An article whose extraction wrote text: the item page offers Read. */
	readable?: boolean;
	/**
	 * A video's caption outcome (phase 7): ok, unavailable, error or too_large.
	 * One item only; the text itself comes from `api.items.transcript(id)`.
	 */
	transcriptState?: 'ok' | 'unavailable' | 'error' | 'too_large';
	transcriptLang?: string;
	readLater?: boolean;
	/** One item only: which archive parts exist (phase 11). Absent = no archive yet. */
	archive?: ArchiveSummary;
	/**
	 * The page image's version: ask this origin for /api/items/{id}/cover?v=…
	 * The version changes when the image does, so a cached copy cannot outlive
	 * the bytes it was made from.
	 */
	cover?: string;
	/**
	 * The item has an archive screenshot: the card's image after the page's own
	 * cover (or when there is none), before the painted cover. Sent on list and
	 * item responses; the screenshot itself is /api/items/{id}/archive/screenshot.
	 */
	hasScreenshot?: boolean;
	/**
	 * The eight-feel cover pick for a save with no picture (plans/15). Absent = the
	 * seeded fallback draws; the item page's picker changes it.
	 */
	coverFeel?: string;
	/**
	 * Whose picture the card wears: the page's own (absent or `page`), the
	 * person's (`custom`), or none, so the painted cover shows (plans/16).
	 */
	coverSource?: 'page' | 'custom' | 'none';
	/** Fields the person has changed by hand; a later read of the page leaves them be. */
	edited?: string[];
	createdAt: string;
	savedAt: string;
	updatedAt: string;
	deletedAt?: string;
};

/**
 * The four highlight colours (design.md §9). The name is what the API stores
 * and what the reader styles; the palette lives in app.css's --hl-* values.
 */
export type HighlightColor = 'amber' | 'magenta' | 'teal' | 'blue';

export const highlightColors: HighlightColor[] = ['amber', 'magenta', 'teal', 'blue'];

/**
 * One highlight (plans/08). `start`/`end` are rune offsets into the reader's
 * text, present only when the highlight is placed; a detached one carries
 * `reason` instead, and an imported one carries `imported` and no span.
 */
export type Highlight = {
	id: string;
	itemId: string;
	quote: string;
	note: string;
	color: HighlightColor;
	detached: boolean;
	imported?: boolean;
	reason?: string;
	start?: number;
	end?: number;
	createdAt: string;
};

/** What the reader posts when the owner highlights a selection. */
export type CreateHighlightInput = {
	quote: string;
	prefix: string;
	suffix: string;
	ordinal: number;
	color?: HighlightColor;
	note?: string;
	lang?: string;
};

/** One item's available archive parts (phase 11). */
export type ArchiveSummary = {
	html: boolean;
	screenshot: boolean;
	pdf: boolean;
	updatedAt?: string;
};

/** The archive viewer's metadata; artifact URLs are redirects to short-lived R2 links. */
export type ArchiveResponse = {
	item: { id: string; title: string; url?: string | null };
	available: boolean;
	html: boolean;
	screenshot: boolean;
	pdf: boolean;
	contentHash?: string;
	updatedAt?: string;
};

/** The reader: sanitised HTML, the normalised text highlights sit in, and them. */
export type ReaderResponse = {
	item: { id: string; title: string; url?: string | null; kind: ItemKind; savedAt: string };
	html: string;
	text: string;
	hash: string;
	blocks: number;
	highlightable: boolean;
	/** True when Glimmer is set up, so the reader offers Listen. */
	listen: boolean;
	highlights: Highlight[];
};

/** One playable audio file of an article's narration. */
export type ListenPart = {
	audio: string;
	duration_ms: number;
};

/**
 * A word on the narration's clock: [start, end, startMs, endMs]. Offsets are
 * code point indices into the reader's own text, so they line up with the DOM
 * source map without any byte conversion in the browser.
 */
export type ListenWord = [number, number, number, number];

export type ListenReady = {
	state: 'ready';
	duration_ms: number;
	parts: ListenPart[];
	words: ListenWord[];
};

export type ListenWaiting = {
	state: 'waiting';
	job?: string;
	done: number;
	total: number;
};

export type ListenFailed = {
	state: 'failed';
	message: string;
};

export type ListenResponse = ListenReady | ListenWaiting | ListenFailed;

/**
 * A save the Worker has accepted and the potato has not pulled yet. The card is
 * greyed out, and opening it does not claim anything (design.md §5).
 */
export type PendingJob = {
	id: string;
	title: string;
	url: string | null;
	source: ItemSource;
	kind: string;
	status: string;
	createdAt: string;
};

export type PendingResponse = {
	jobs: PendingJob[];
};

/** Needs attention: the page of undismissed failures plus every waiting row's count. */
export type AttentionResponse = {
	items: Item[];
	total: number;
};

export type ItemListResponse = {
	items: Item[];
	/** Opaque; pass it back to get the next page. null when there is no more. */
	next: string | null;
};

export type SaveItemResponse = {
	item: Item;
	merged: boolean;
};

/**
 * One import's accounting, as the server's importer.Report serialises it. The
 * counts add up (imported + merged + skipped + failed = total), so the page
 * shows them rather than re-deriving them.
 */
export type ImportReport = {
	total: number;
	imported: number;
	merged: number;
	skipped: number;
	failed: number;
	/** Dry run only: what the real run would create. */
	spaces_to_create?: number;
	spaces_created?: number;
	favourites: number;
	highlights: number;
	unknown_columns?: string[];
	file_warnings?: string[];
	errors?: { record: number; url: string; reason: string }[];
};

/** running|cancelled|done — a cancelled run is resumable, a done one is not. */
export type ImportRunState = 'running' | 'cancelled' | 'done';

export type ImportRun = {
	id: string;
	state: ImportRunState;
	/** Records read, which is where a resume starts. */
	checkpoint: number;
	startedAt: string;
	finishedAt?: string | null;
	report?: ImportReport;
};

/**
 * The poll, and the answer to starting one. Bytes are the honest progress: the
 * file is read once, front to back, and the checkpoint only moves every hundred
 * records.
 */
export type ImportStatusResponse = {
	running: boolean;
	/** The last run says running and nothing is doing it: a restart mid-import. */
	resumable: boolean;
	bytesRead?: number;
	bytesTotal?: number;
	run: ImportRun | null;
};

export type ImportDryRunResponse = {
	dryRun: boolean;
	bytesTotal: number;
	report: ImportReport;
};

export type LookupResponse = {
	exists: boolean;
	item?: Item;
};

export type CreateItemInput = {
	url?: string;
	note?: string;
	title?: string;
	readLater?: boolean;
	source?: 'app' | 'quick' | 'share';
};

export type UpdateItemInput = {
	title?: string;
	note?: string;
	summary?: string;
	kind?: ItemKind;
	readLater?: boolean;
	/** Replaces the manual tag set; AI tags are left alone. */
	tags?: string[];
	/** The eight-feel cover pick; an empty string clears it (plans/15). */
	coverFeel?: string;
	/** A new link. The page is read again. */
	url?: string;
	/** The original date and the saved date, as RFC 3339 (plans/16). */
	createdAt?: string;
	savedAt?: string;
	/** `page` puts the page's own picture back; `none` shows the painted cover. */
	coverSource?: 'page' | 'none';
	/** Fields to hand back to the reader of the page: `title`, `summary`, … */
	reset?: string[];
};

/** An edit's answer. `adjusted` names a date that moved with the one that was set. */
export type UpdateItemResponse = {
	item: Item;
	adjusted?: Array<'createdAt' | 'savedAt'>;
};

/** One public door as Settings shows it. The token itself is never in a listing. */
export type Door = {
	id: string;
	label: string;
	state: 'active' | 'revoked' | 'unset';
	lastSeenAt: string | null;
};

export type DoorsResponse = {
	/** False when no Worker is connected, so there is nothing to manage. */
	configured: boolean;
	doors: Door[];
};

/**
 * A rotation's answer. `token` is shown once and is not recoverable afterwards.
 * `webhook` is only present for Telegram: whether the new secret reached it.
 */
export type RotatedDoor = {
	id: string;
	token: string;
	webhook?: 'set' | 'failed' | 'skipped';
};

export type SpaceKind = 'auto' | 'saved' | 'manual';

export type Space = {
	id: string;
	slug?: string;
	name: string;
	kind: SpaceKind;
	rule: Record<string, unknown>;
	count: number;
	/** Curated icon key; absent/empty falls back to a folder (plans/14). */
	icon?: string;
	/** The shelf heading id; absent = ungrouped. */
	groupId?: string;
};

/** A user-named heading on the Spaces list and the desktop drawer (plans/14). */
export type SpaceGroup = {
	id: string;
	name: string;
	position: number;
};

export type SpaceListResponse = {
	spaces: Space[];
	groups: SpaceGroup[];
};

export type SearchSpaceRule = {
	tags_all?: string[];
	tags_any?: string[];
	kinds?: string[];
	sources?: string[];
	within_days?: number;
	after?: string;
	before?: string;
	text?: string;
	similar_to_item?: string;
};

export type Tag = { id: number; name: string; count: number };

export type SpaceSuggestion = { id: string; label: string; rule: SearchSpaceRule };

export const api = {
	version: () => request<VersionResponse>('/api/version'),

	status: () => request<StatusResponse>('/api/status'),

	items: {
		/** Newest saved first. `deleted` asks for the Recently deleted view. */
		list: (options: { limit?: number; cursor?: string | null; deleted?: boolean } = {}) => {
			const query = new URLSearchParams();
			if (options.limit) query.set('limit', String(options.limit));
			if (options.cursor) query.set('cursor', options.cursor);
			if (options.deleted) query.set('deleted', 'true');
			const suffix = query.size > 0 ? `?${query}` : '';
			return request<ItemListResponse>(`/api/items${suffix}`);
		},
		get: (id: string) => request<{ item: Item }>(`/api/items/${encodeURIComponent(id)}`),
		create: (input: CreateItemInput) =>
			request<SaveItemResponse>('/api/items', jsonRequest('POST', input)),
		/** A new image item, or a link with pictures attached (multipart). */
		upload: (input: {
			files: File[];
			url?: string;
			note?: string;
			title?: string;
			readLater?: boolean;
		}) => {
			const form = new FormData();
			if (input.url?.trim()) form.append('url', input.url.trim());
			if (input.note?.trim()) form.append('note', input.note.trim());
			if (input.title?.trim()) form.append('title', input.title.trim());
			if (input.readLater) form.append('readLater', 'true');
			for (const file of input.files) form.append('image', file, file.name);
			return request<SaveItemResponse>('/api/items/upload', { method: 'POST', body: form });
		},
		/** Adds more pictures to an existing item's gallery. */
		addMedia: (id: string, files: File[]) => {
			const form = new FormData();
			for (const file of files) form.append('image', file, file.name);
			return request<{ item: Item }>(`/api/items/${encodeURIComponent(id)}/media`, {
				method: 'POST',
				body: form
			});
		},
		update: (id: string, input: UpdateItemInput) =>
			request<UpdateItemResponse>(`/api/items/${encodeURIComponent(id)}`, jsonRequest('PATCH', input)),
		/** Replaces the picture with an uploaded image or a pasted image address. */
		setCover: (id: string, source: Blob | { url: string }) =>
			request<UpdateItemResponse>(
				`/api/items/${encodeURIComponent(id)}/cover`,
				source instanceof Blob
					? { method: 'PUT', headers: { 'content-type': source.type }, body: source }
					: jsonRequest('PUT', source)
			),
		/** Takes the page's image off, so the painted cover shows. */
		removeCover: (id: string) =>
			request<UpdateItemResponse>(`/api/items/${encodeURIComponent(id)}/cover`, {
				method: 'DELETE'
			}),
		remove: (id: string) =>
			request<void>(`/api/items/${encodeURIComponent(id)}`, { method: 'DELETE' }),
		restore: (id: string) =>
			request<{ item: Item }>(`/api/items/${encodeURIComponent(id)}/restore`, { method: 'POST' }),
		/** Puts a failed item back in the enrichment queue. */
		retry: (id: string) =>
			request<{ item: Item }>(`/api/items/${encodeURIComponent(id)}/retry`, { method: 'POST' }),
		/** Forces the page to be fetched and read again; hand edits stay. */
		fetch: (id: string) =>
			request<UpdateItemResponse>(`/api/items/${encodeURIComponent(id)}/fetch`, { method: 'POST' }),
		/** Forces the model to rewrite the summary and tags; may fetch if no text is stored. */
		summarize: (id: string) =>
			request<UpdateItemResponse>(`/api/items/${encodeURIComponent(id)}/summarize`, { method: 'POST' }),
		/** The merge question lives on the server; the UI never re-implements it. */
		lookup: (url: string) =>
			request<LookupResponse>(`/api/items/lookup?url=${encodeURIComponent(url)}`),
		/** Quiet "similar items" row: up to six embedding neighbours, never self. */
		related: (id: string) =>
			request<{ items: Item[] }>(`/api/items/${encodeURIComponent(id)}/related`),
		/** The reader: sanitised HTML, normalised text, and highlights placed in it. */
		reader: (id: string) => request<ReaderResponse>(`/api/items/${encodeURIComponent(id)}/reader`),
		/** Starts (or finds) narration for the article and returns the timeline or the job to poll. */
		listenStart: (id: string) =>
			request<ListenResponse>(`/api/items/${encodeURIComponent(id)}/listen`, { method: 'POST' }),
		/** Polls a narration job; done answers with the ready timeline. */
		listenPoll: (id: string, job: string) =>
			request<ListenResponse>(
				`/api/items/${encodeURIComponent(id)}/listen/${encodeURIComponent(job)}`
			),
		/** A video's caption track for the transcript panel; text only when state is ok. */
		transcript: (id: string) =>
			request<TranscriptResponse>(`/api/items/${encodeURIComponent(id)}/transcript`),
		/** Which archive artifacts exist, and the item's title for the viewer. */
		archive: (id: string) =>
			request<ArchiveResponse>(`/api/items/${encodeURIComponent(id)}/archive`)
	},

	notes: {
		/** Renders Markdown through the reader's sanitiser, for the preview toggle. */
		preview: (note: string) =>
			request<{ html: string }>('/api/notes/preview', jsonRequest('POST', { note }))
	},

	highlights: {
		list: (itemId: string) =>
			request<{ highlights: Highlight[] }>(`/api/items/${encodeURIComponent(itemId)}/highlights`),
		create: (itemId: string, input: CreateHighlightInput) =>
			request<{ highlight: Highlight }>(
				`/api/items/${encodeURIComponent(itemId)}/highlights`,
				jsonRequest('POST', input)
			),
		update: (id: string, input: { note?: string; color?: HighlightColor }) =>
			request<{ highlight: Highlight }>(`/api/highlights/${encodeURIComponent(id)}`, jsonRequest('PATCH', input)),
		remove: (id: string) => request<void>(`/api/highlights/${encodeURIComponent(id)}`, { method: 'DELETE' })
	},

	doors: {
		list: () => request<DoorsResponse>('/api/doors'),
		/** Replaces the door's token; the old one stops working at once. */
		rotate: (id: string) =>
			request<RotatedDoor>(`/api/doors/${encodeURIComponent(id)}/rotate`, { method: 'POST' }),
		revoke: (id: string) =>
			request<{ id: string; revoked: boolean }>(`/api/doors/${encodeURIComponent(id)}/revoke`, {
				method: 'POST'
			}),
	},

	pending: {
		/** Read-only: the Worker's queued + claimed jobs that are not items yet. */
		list: () => request<PendingResponse>('/api/pending')
	},

	spaces: {
		list: () => request<SpaceListResponse>('/api/spaces'),
		items: (id: string, options: { limit?: number; cursor?: string | null } = {}) => {
			const query = new URLSearchParams();
			if (options.limit) query.set('limit', String(options.limit));
			if (options.cursor) query.set('cursor', options.cursor);
			const suffix = query.size > 0 ? `?${query}` : '';
			return request<ItemListResponse>(`/api/spaces/${encodeURIComponent(id)}/items${suffix}`);
		},
		create: (input: {
			name: string;
			kind?: SpaceKind;
			rule?: SearchSpaceRule;
			icon?: string;
			groupId?: string | null;
		}) => request<{ space: Space }>('/api/spaces', jsonRequest('POST', input)),
		update: (
			id: string,
			input: {
				name?: string;
				kind?: SpaceKind;
				rule?: SearchSpaceRule;
				icon?: string;
				groupId?: string | null;
			}
		) => request<{ space: Space }>(`/api/spaces/${encodeURIComponent(id)}`, jsonRequest('PATCH', input)),
		remove: (id: string) =>
			request<void>(`/api/spaces/${encodeURIComponent(id)}`, { method: 'DELETE' }),
		/** Server-evaluated live count for the editor's rule preview. */
		preview: (rule: SearchSpaceRule) =>
			request<{ count: number }>('/api/spaces/preview', jsonRequest('POST', { rule })),
		addItem: (spaceId: string, itemId: string) =>
			request<void>(`/api/spaces/${encodeURIComponent(spaceId)}/items`, jsonRequest('POST', { itemId })),
		removeItem: (spaceId: string, itemId: string) =>
			request<void>(
				`/api/spaces/${encodeURIComponent(spaceId)}/items/${encodeURIComponent(itemId)}`,
				{ method: 'DELETE' }
			)
	},

	spaceGroups: {
		list: () => request<{ groups: SpaceGroup[] }>('/api/space-groups'),
		create: (name: string) =>
			request<{ group: SpaceGroup }>('/api/space-groups', jsonRequest('POST', { name })),
		update: (id: string, input: { name?: string; position?: number }) =>
			request<{ group: SpaceGroup }>(
				`/api/space-groups/${encodeURIComponent(id)}`,
				jsonRequest('PATCH', input)
			),
		remove: (id: string) =>
			request<void>(`/api/space-groups/${encodeURIComponent(id)}`, { method: 'DELETE' })
	},

	bulk: (input: {
		action: 'delete' | 'tag' | 'add-to-space' | 'refresh' | 'purge';
		ids: string[];
		tags?: string[];
		spaceId?: string;
	}) => request<{ changed: number }>('/api/bulk', jsonRequest('POST', input)),

	suggestions: {
		list: () => request<{ suggestions: SpaceSuggestion[] }>('/api/suggestions'),
		accept: (id: string, name: string) =>
			request<{ space: Space }>(`/api/suggestions/${encodeURIComponent(id)}/accept`, jsonRequest('POST', { name })),
		dismiss: (id: string) =>
			request<void>(`/api/suggestions/${encodeURIComponent(id)}/dismiss`, { method: 'POST' })
	},

	tags: {
		list: () => request<{ tags: Tag[] }>('/api/tags'),
		rename: (id: number, name: string) =>
			request<{ tag: Tag }>(`/api/tags/${id}`, jsonRequest('PATCH', { name })),
		merge: (id: number, into: number) =>
			request<void>(`/api/tags/${id}/merge`, jsonRequest('POST', { into })),
		remove: (id: number) => request<void>(`/api/tags/${id}`, { method: 'DELETE' })
	},

	usage: {
		get: (days = 30) => request<UsageResponse>(`/api/usage?days=${days}`)
	},

	attention: {
		/** Undismissed enrichment failures, read from the item rows so a restart keeps them. */
		list: (options: { limit?: number } = {}) => {
			const suffix = options.limit ? `?limit=${options.limit}` : '';
			return request<AttentionResponse>(`/api/attention${suffix}`);
		},
		/** Hides one failure from the list and the count; the row stays failed. */
		dismiss: (id: string) =>
			request<void>(`/api/items/${encodeURIComponent(id)}/attention/dismiss`, { method: 'POST' }),
		dismissAll: () =>
			request<{ dismissed: number }>('/api/attention/dismiss-all', { method: 'POST' }),
		retryAll: () =>
			request<{ retried: number; remaining: number }>('/api/attention/retry-all', { method: 'POST' })
	},

	update: {
		/** Asks the watcher to resolve `latest`; it writes available.json later. */
		check: () => request<UpdateActionResponse>('/api/update/check', { method: 'POST' }),
		available: () => request<AvailableResponse>('/api/update/available'),
		/** Asks the watcher to apply the pinned digest. Never names an image. */
		start: () => request<UpdateActionResponse>('/api/update/start', { method: 'POST' }),
		status: () => request<UpdateStatusResponse>('/api/update/status')
	},

	import: {
		/**
		 * The upload is the file itself: no multipart, no field name. The dry run
		 * reads the whole file and writes nothing, which is what gets run against
		 * the real export before anything is committed (plans/05).
		 */
		dryRun: (file: Blob) =>
			request<ImportDryRunResponse>('/api/import?dryRun=1', {
				method: 'POST',
				headers: { 'content-type': 'application/octet-stream' },
				body: file
			}),
		/** Answers as soon as the run has started; poll status for the rest. */
		start: (file: Blob, options: { enrich?: boolean } = {}) =>
			request<ImportStatusResponse>(`/api/import${options.enrich ? '?enrich=1' : ''}`, {
				method: 'POST',
				headers: { 'content-type': 'application/octet-stream' },
				body: file
			}),
		status: () => request<ImportStatusResponse>('/api/import/status'),
		/** Stops at the next record; uploading the same file resumes it. */
		cancel: () => request<{ status: string }>('/api/import/cancel', { method: 'POST' })
	}
};
