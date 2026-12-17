<script lang="ts">
	// The bottom-band search pill: a glassy bar that widens the page's quiet
	// bottom band (the plus keeps the right corner) and opens a results panel
	// above itself. Instant: 200 ms debounce, in-flight requests aborted on the
	// next keystroke, URL `?q=` kept in step so a search is shareable.
	import { onMount } from 'svelte';
	import { daysAgoDate, fetchSearch, type SearchResult } from '#lib/search';

	import Icon from './Icon.svelte';

	const sources = ['app', 'telegram', 'shortcut', 'quick', 'share', 'import'];
	const kinds = [
		'article',
		'product',
		'book',
		'recipe',
		'video',
		'tweet',
		'note',
		'image',
		'paper',
		'podcast',
		'place',
		'movie'
	];

	let query = $state('');
	let kind = $state('');
	let tag = $state('');
	let source = $state('');
	let recent = $state(false);
	let results = $state<SearchResult[]>([]);
	let next = $state<string | null>(null);
	let loading = $state(false);
	let loadingMore = $state(false);
	let error = $state<string | null>(null);
	let input = $state<HTMLInputElement | null>(null);
	let deadline = 200;

	let timer: ReturnType<typeof setTimeout> | undefined;
	let controller: AbortController | undefined;

	const open = $derived(query.trim().length >= 2);
	let degraded = $state(false);

	function syncUrl(q: string, k: string) {
		if (typeof window === 'undefined') return;
		const url = new URL(window.location.href);
		if (q.trim().length >= 2) {
			url.searchParams.set('q', q.trim());
			if (k) url.searchParams.set('kind', k);
			else url.searchParams.delete('kind');
		} else {
			url.searchParams.delete('q');
			url.searchParams.delete('kind');
		}
		window.history.replaceState(window.history.state, '', url);
	}

	function filters() {
		return {
			kinds: kind ? [kind] : [],
			tags: tag.trim() ? [tag.trim()] : [],
			sources: source ? [source] : [],
			after: recent ? daysAgoDate(90) : undefined
		};
	}

	async function run(cursor: string | null = null) {
		if (query.trim().length < 2) return;
		controller?.abort();
		// Capture this call's controller: a newer run replaces `controller`,
		// and this call's catch/finally must read its own aborted state.
		const ctrl = new AbortController();
		controller = ctrl;
		if (cursor) loadingMore = true;
		else loading = true;
		error = null;
		try {
			const page = await fetchSearch(query, { ...filters(), limit: 20, cursor }, ctrl.signal);
			if (ctrl.signal.aborted) return;
			degraded = Boolean(page.degraded);
			if (cursor) results = [...results, ...page.items];
			else results = page.items;
			next = page.next;
		} catch (err) {
			if (ctrl.signal.aborted) return;
			error = err instanceof Error ? err.message : 'Search failed';
		} finally {
			if (!ctrl.signal.aborted) {
				loading = false;
				loadingMore = false;
			}
		}
	}

	function clear() {
		query = '';
		kind = '';
		tag = '';
		source = '';
		recent = false;
		results = [];
		next = null;
		error = null;
		input?.focus();
	}

	$effect(() => {
		const q = query;
		const k = kind;
		const r = recent;
		void tag;
		void source;
		void r;
		syncUrl(q, k);
		clearTimeout(timer);
		if (q.trim().length < 2) {
			controller?.abort();
			results = [];
			next = null;
			loading = false;
			error = null;
			return;
		}
		timer = setTimeout(() => {
			void run();
		}, deadline);
		return () => clearTimeout(timer);
	});

	onMount(() => {
		const params = new URLSearchParams(window.location.search);
		const q = params.get('q') ?? '';
		const k = params.get('kind') ?? '';
		if (q) query = q;
		if (k && kinds.includes(k)) kind = k;

		function onKey(event: KeyboardEvent) {
			const target = event.target as HTMLElement | null;
			const typing =
				target &&
				(target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable);
			if (event.key === '/' && !typing) {
				event.preventDefault();
				input?.focus();
			} else if (event.key === 'Escape') {
				if (query || document.activeElement === input) {
					event.preventDefault();
					clear();
					input?.blur();
				}
			}
		}
		window.addEventListener('keydown', onKey);
		return () => window.removeEventListener('keydown', onKey);
	});
</script>

<div class="search-dock" class:open>
	{#if open}
		<div class="search-panel glass" role="region" aria-label="Search results">
			<div class="search-chips" role="group" aria-label="Filter by kind">
				<button
					class="search-chip"
					class:on={kind === ''}
					type="button"
					aria-pressed={kind === ''}
					onclick={() => (kind = '')}>All</button
				>
				{#each kinds as k (k)}
					<button
						class="search-chip"
						class:on={kind === k}
						type="button"
						aria-pressed={kind === k}
						onclick={() => (kind = kind === k ? '' : k)}>{k}</button
					>
				{/each}
				<button
					class="search-chip"
					class:on={recent}
					type="button"
					aria-pressed={recent}
					onclick={() => (recent = !recent)}>Last 90 days</button
				>
			</div>
			<div class="search-chips" role="group" aria-label="Filter by tag and source">
				<input
					class="search-chip-input"
					type="text"
					bind:value={tag}
					placeholder="tag…"
					aria-label="Filter by tag"
					autocomplete="off"
					spellcheck="false"
				/>
				{#each sources as src (src)}
					<button
						class="search-chip"
						class:on={source === src}
						type="button"
						aria-pressed={source === src}
						onclick={() => (source = source === src ? '' : src)}>{src}</button
					>
				{/each}
				{#if kind || tag.trim() || source || recent}
					<button
						class="search-chip clear"
						type="button"
						onclick={() => ((kind = ''), (tag = ''), (source = ''), (recent = false))}
					>
						Clear filters
					</button>
				{/if}
			</div>

			{#if degraded}
				<p class="search-note dim">Keyword results only — the semantic index is not available.</p>
			{/if}

			{#if error}
				<p class="search-note" role="alert">{error}</p>
			{:else if loading && results.length === 0}
				<p class="search-note dim" role="status">Searching…</p>
			{:else if results.length === 0 && !loading}
				<p class="search-note dim">Nothing matches “{query.trim()}”.</p>
			{:else}
				<ul class="search-results">
					{#each results as item (item.id)}
						<li>
							<a class="search-hit" href={`/item/${item.id}`}>
								<span class="search-hit-kind">{item.kind}</span>
								<strong>{item.title || item.url || 'Untitled'}</strong>
								{#if item.snippet || item.summary}
									<span class="search-hit-sub">{item.snippet || item.summary}</span>
								{/if}
							</a>
						</li>
					{/each}
				</ul>
				{#if next}
					<button class="btn sm ghost" type="button" onclick={() => run(next)} disabled={loadingMore}>
						{loadingMore ? 'Loading…' : 'More'}
					</button>
				{/if}
			{/if}
		</div>
	{/if}

	<form class="search-pill glass" role="search" onsubmit={(event) => (event.preventDefault(), run())}>
		<Icon name="search" size={17} />
		<input
			bind:this={input}
			bind:value={query}
			type="search"
			placeholder="Search the library…"
			aria-label="Search the library"
			autocomplete="off"
			spellcheck="false"
		/>
		{#if query}
			<button class="search-clear" type="button" aria-label="Clear search" onclick={clear}>
				<Icon name="x" size={14} />
			</button>
		{/if}
	</form>
</div>
