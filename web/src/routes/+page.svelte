<script lang="ts">
	// Home: the library grid, the composer, and the first-run state. Phase 2's
	// feed is deliberately plain — no Spaces, tags or search rails until their
	// phases land; what is here is real data from /api/items.
	import { onMount } from 'svelte';

	import { api, isApiError, type Item, type PendingJob, type Space } from '#lib/api';
	import { splitColumns } from '#lib/feed';

	import Card from '../lib/components/Card.svelte';
	import Composer from '../lib/components/Composer.svelte';
	import CoverArt from '../lib/components/CoverArt.svelte';
	import SearchBar from '../lib/components/SearchBar.svelte';
	import Icon from '../lib/components/Icon.svelte';

	let items = $state<Item[]>([]);
	let next = $state<string | null>(null);
	let loading = $state(true);
	let loadingMore = $state(false);
	let problem = $state<string | null>(null);
	let composing = $state(false);
	let toast = $state<string | null>(null);
	let pending = $state<PendingJob[]>([]);
	let pendingGone = $state(false);
	let lastPending = new Set<string>();
	let failed = $state<Item[]>([]);
	let attentionDismissed = $state(false);
	let retrying = $state<string | null>(null);
	// The whole library's count from /api/status, not just the loaded page: the
	// toolbar says how many saves there are, which is a different question from
	// how many are on screen.
	let total = $state<number | null>(null);
	// Space chips are the library's primary navigation (phase 9/10): All plus
	// every Space, ordered by usage by the server.
	let spaces = $state<Space[]>([]);
	let activeSpace = $state('');
	const manualSpaces = $derived(spaces.filter((space) => space.kind === 'manual'));
	let selecting = $state(false);
	let selected = $state<Set<string>>(new Set());
	let bulkBusy = $state(false);
	let bulkProblem = $state<string | null>(null);
	let bulkTag = $state('');
	let bulkSpace = $state('');
	let pressTimer: ReturnType<typeof setTimeout> | undefined;
	let pressId: string | null = null;
	let suppressClick = false;
	// First-run only when the library itself is empty — an empty Space or a
	// chip switch must never hide the toolbar and chips behind "Bring
	// something in".
	const emptyLibrary = $derived(
		!loading &&
			pending.length === 0 &&
			(total === 0 ||
				(total === null && !activeSpace && items.length === 0 && next === null && spaces.length === 0))
	);
	// Every feed request (reload, chip switch, load more) carries the current
	// sequence; an older response landing late is dropped, like the item page.
	let feedSeq = 0;

	// The grid is round-robin, not CSS columns: the top row is the newest saves in
	// order, reading left to right (#51). --cols in app.css owns the breakpoints;
	// the ResizeObserver below reads the resolved value back, so the media queries
	// are not duplicated here.
	type FeedEntry =
		| { key: string; kind: 'pending'; job: PendingJob }
		| { key: string; kind: 'item'; item: Item };

	let cols = $state(4);
	let feed = $state<HTMLDivElement | null>(null);

	let entries = $derived<FeedEntry[]>([
		...pending.map((job) => ({ key: job.id, kind: 'pending' as const, job })),
		...items.map((item) => ({ key: item.id, kind: 'item' as const, item }))
	]);
	let columns = $derived(splitColumns(entries, cols));

	let toastTimer: ReturnType<typeof setTimeout> | undefined;

	function say(message: string) {
		toast = message;
		clearTimeout(toastTimer);
		toastTimer = setTimeout(() => (toast = null), 4000);
	}

	function message(error: unknown): string {
		if (isApiError(error)) {
			if (error.status === 403) {
				return 'Not signed in through Tailscale. Open Harbor from its tailnet address.';
			}
			return error.message;
		}
		return error instanceof Error ? error.message : 'Could not read the library.';
	}

	async function load() {
		const seq = ++feedSeq;
		// A full reload supersedes any in-flight chip switch or load-more; its
		// finally will skip the reset (stale seq), so clear the shared spinner
		// here or it could stay stuck true.
		loadingMore = false;
		problem = null;
		try {
			const [page, status] = await Promise.all([
				activeSpace ? api.spaces.items(activeSpace, { limit: 30 }) : api.items.list({ limit: 30 }),
				api.status().catch(() => null)
			]);
			if (seq !== feedSeq) return;
			items = page.items;
			next = page.next ?? null;
			if (status) total = status.items_total;
			// Counts and usage order are live: refresh the chips with the feed.
			void loadSpaces();
		} catch (error) {
			if (seq !== feedSeq) return;
			problem = message(error);
		} finally {
			if (seq === feedSeq) loading = false;
		}
	}

	async function chooseSpace(id: string) {
		if (activeSpace === id) return;
		const seq = ++feedSeq;
		activeSpace = id;
		items = [];
		next = null;
		problem = null;
		loadingMore = true;
		try {
			const page = id
				? await api.spaces.items(id, { limit: 30 })
				: await api.items.list({ limit: 30 });
			if (seq !== feedSeq) return;
			items = page.items;
			next = page.next ?? null;
		} catch (error) {
			if (seq !== feedSeq) return;
			problem = message(error);
		} finally {
			if (seq === feedSeq) loadingMore = false;
		}
	}

	function toggleSelecting() {
		selecting = !selecting;
		if (!selecting) {
			selected = new Set();
			bulkProblem = null;
		}
	}

	function togglePick(id: string) {
		const next = new Set(selected);
		if (next.has(id)) next.delete(id);
		else next.add(id);
		selected = next;
	}

	// Touch long-press selects an item and enters selection mode; a mouse uses
	// the Select button or `x`. The timer is cancelled on movement/up.
	function startPress(event: PointerEvent, id: string) {
		if (selecting || event.pointerType === 'mouse') return;
		pressId = id;
		clearTimeout(pressTimer);
		pressTimer = setTimeout(() => {
			if (pressId === id) {
				suppressClick = true;
				selecting = true;
				togglePick(id);
				setTimeout(() => (suppressClick = false), 600);
			}
			pressId = null;
		}, 500);
	}

	function cancelPress() {
		clearTimeout(pressTimer);
		pressId = null;
	}

	async function runBulk(
		action: 'delete' | 'tag' | 'add-to-space' | 'refresh',
		extra: { tags?: string[]; spaceId?: string } = {}
	) {
		if (selected.size === 0 || bulkBusy) return;
		if (action === 'delete') {
			if (!confirm(`Move ${selected.size} item${selected.size === 1 ? '' : 's'} to Recently deleted?`)) return;
		}
		if (action === 'refresh' && selected.size > 50) {
			bulkProblem = 'Refresh is capped at 50 items per batch.';
			return;
		}
		bulkBusy = true;
		bulkProblem = null;
		try {
			await api.bulk({ action, ids: [...selected], ...extra });
			selected = new Set();
			selecting = false;
			bulkTag = '';
			bulkSpace = '';
			await load();
		} catch (error) {
			bulkProblem = message(error);
		} finally {
			bulkBusy = false;
		}
	}

	function loadSpaces() {
		api.spaces
			.list()
			.then((res) => (spaces = res.spaces))
			.catch(() => (spaces = []));
	}

	async function loadMore() {
		if (!next || loadingMore) return;
		const seq = feedSeq;
		loadingMore = true;
		try {
			const page = activeSpace
				? await api.spaces.items(activeSpace, { limit: 30, cursor: next })
				: await api.items.list({ limit: 30, cursor: next });
			if (seq !== feedSeq) return;
			items = [...items, ...page.items];
			next = page.next;
		} catch (error) {
			if (seq !== feedSeq) return;
			problem = message(error);
		} finally {
			if (seq === feedSeq) loadingMore = false;
		}
	}

	async function loadAttention() {
		try {
			const answer = await api.attention.list();
			failed = answer.items;
			// The row says what the person can do; the Go error is a diagnostic, so it
			// goes to the console rather than onto the canvas (#107).
			for (const entry of answer.items) {
				if (entry.lastError) console.warn(`harbor: ${entry.id} needs another read: ${entry.lastError}`);
			}
		} catch {
			// The library itself is fine; the strip is an optional warning.
		}
	}

	async function retry(item: Item) {
		retrying = item.id;
		try {
			await api.items.retry(item.id);
			failed = failed.filter((entry) => entry.id !== item.id);
			say('Retrying. It will leave the queue in a minute.');
			void loadPending();
		} catch (error) {
			problem = message(error);
		} finally {
			retrying = null;
		}
	}

	function saved(item: Item, merged: boolean) {
		composing = false;
		say(merged ? `Merged into “${item.title || item.url}”` : 'Saved.');
		void load();
		void loadPending();
	}

	// The pending window follows the 30 s loop, but only while the tab is
	// visible. A job that disappears from the list has become an item, which is
	// the moment to reload the feed (design.md §5).
	async function loadPending() {
		try {
			const answer = await api.pending.list();
			const ids = new Set(answer.jobs.map((job) => job.id));
			const finished = [...lastPending].some((id) => !ids.has(id));
			pending = answer.jobs;
			pendingGone = false;
			lastPending = ids;
			if (finished) await load();
		} catch {
			// That new saves are not arriving is the human fact; which component is down
			// is not, and nobody at this screen can act on the name.
			pendingGone = true;
		}
	}

	function pendingTitle(job: PendingJob): string {
		if (!job.url) return job.title;
		try {
			return job.title === job.url ? new URL(job.url).hostname.replace(/^www\./, '') : job.title;
		} catch {
			return job.title;
		}
	}

	function pendingAge(iso: string): string {
		const seconds = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
		if (seconds < 60) return 'now';
		if (seconds < 3600) return `${Math.round(seconds / 60)}m`;
		return `${Math.round(seconds / 3600)}h`;
	}

	onMount(() => {
		void load();
		loadSpaces();
		void loadPending();
		void loadAttention();
		const timer = setInterval(() => {
			if (document.visibilityState === 'visible') {
				void loadPending();
				void loadAttention();
			}
		}, 30_000);
		function onKey(event: KeyboardEvent) {
			const target = event.target as HTMLElement | null;
			const typing =
				target &&
				(target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable);
			if (event.key === 'x' && !typing && !composing && !selecting) {
				event.preventDefault();
				selecting = true;
			} else if (event.key === 'Escape' && selecting) {
				event.preventDefault();
				toggleSelecting();
			}
		}
		window.addEventListener('keydown', onKey);
		return () => {
			clearInterval(timer);
			window.removeEventListener('keydown', onKey);
		};
	});

	// The feed only exists once the library has answered, so this re-attaches when
	// it appears. --cols flips in app.css's container queries; reading the computed
	// value is how that reaches the split without a second copy of the breakpoints.
	$effect(() => {
		const node = feed;
		if (!node) return;

		const read = () => {
			const resolved = Number.parseInt(getComputedStyle(node).getPropertyValue('--cols'), 10);
			if (Number.isFinite(resolved) && resolved >= 1 && resolved !== cols) cols = resolved;
		};

		read();
		const observer = new ResizeObserver(read);
		observer.observe(node.closest('.app') ?? node);
		return () => observer.disconnect();
	});
</script>

<svelte:head>
	<title>Harbor</title>
</svelte:head>

{#if loading}
	<div class="empty" role="status">
		<span class="beacon waiting" aria-hidden="true"></span>
		<p>Reading the library…</p>
	</div>
{:else if problem && items.length === 0}
	<div class="empty">
		<span class="beacon" aria-hidden="true"></span>
		<h3>The library did not answer.</h3>
		<p>{problem}</p>
		<button class="btn" onclick={load}><Icon name="refresh" /> Try again</button>
	</div>
{:else if emptyLibrary}
	<!-- The first-run screen. Both paths work, so neither carries a status label:
	     a badge is for exceptional state, and this block only renders when the
	     library is empty and both are live. -->
	<header class="pagehead hero">
		<span class="beacon" aria-hidden="true"></span>
		<h1 class="h1">Bring something in.</h1>
		<p class="lead">
			Your library is empty. Import the old one, or save a single link and watch it appear.
		</p>
	</header>

	<div class="firstrun">
		<section class="path">
			<h2 class="h3">Import your Raindrop library</h2>
			<p>
				CSV and Netscape HTML, merged by canonical link, so importing twice is safe. Collections become
				Spaces, and your highlights come with them.
			</p>
			<a class="btn pri" href="/settings/import"><Icon name="plus" /> Import a file</a>
		</section>

		<section class="path">
			<h2 class="h3">Paste a first link</h2>
			<p>Saved in one motion. A note is enough, too — the composer takes either.</p>
			<button class="btn" onclick={() => (composing = true)}>
				<Icon name="plus" /> Save something
			</button>
		</section>
	</div>
{:else}
	<div class="toolbar">
		<h1 class="h2">Library</h1>
		<button class="btn sm ghost" type="button" onclick={toggleSelecting} aria-pressed={selecting}>
			{selecting ? 'Done' : 'Select'}
		</button>
		<span class="dim num">
			{#if total !== null}
				{total.toLocaleString()} item{total === 1 ? '' : 's'}
			{:else}
				{items.length}{next ? '+' : ''} item{items.length === 1 ? '' : 's'}
			{/if}
		</span>
	</div>

	<nav class="space-chips" aria-label="Spaces">
		<button
			class="search-chip"
			class:on={activeSpace === ''}
			type="button"
			aria-pressed={activeSpace === ''}
			onclick={() => chooseSpace('')}>All</button
		>
		{#each spaces as space (space.id)}
			<button
				class="search-chip"
				class:on={activeSpace === space.id}
				type="button"
				aria-pressed={activeSpace === space.id}
				onclick={() => chooseSpace(space.id)}
			>
				{space.name} <span class="chip-count">{space.count}</span>
			</button>
		{/each}
		<a class="search-chip clear" href="/settings/spaces">Manage</a>
	</nav>

	{#if problem}
		<div class="callout amb banner" role="status">
			<Icon name="alert" size={16} />
			<span>{problem}</span>
			<button class="btn sm ghost" onclick={load}>Retry</button>
		</div>
	{/if}

	{#if failed.length > 0 && !attentionDismissed}
		<div class="attention" role="status">
			<div class="attention-head">
				<Icon name="alert" size={15} />
				<strong
					>{failed.length} save{failed.length === 1 ? '' : 's'} still need{failed.length === 1
						? 's'
						: ''} reading.</strong
				>
				<span class="dim">The saves are safe; only the title, summary and tags are missing.</span>
				<button class="btn sm ghost" onclick={() => (attentionDismissed = true)}>
					Not now
				</button>
			</div>
			{#each failed.slice(0, 3) as entry (entry.id)}
				<div class="attention-row">
					<span class="grow">{entry.title || entry.url || 'Untitled note'}</span>
					<button class="btn sm" onclick={() => retry(entry)} disabled={retrying === entry.id}>
						{retrying === entry.id ? 'Retrying…' : 'Retry'}
					</button>
				</div>
			{/each}
		</div>
	{/if}

	{#if pendingGone}
		<p class="pending-note" role="status">
			<Icon name="alert" size={14} /> New saves are not arriving right now. Anything already in the library
			is fine.
		</p>
	{/if}

	{#if loadingMore && items.length === 0}
		<p class="hint" role="status">Loading…</p>
	{:else if items.length === 0 && next === null && activeSpace}
		<div class="empty"><p>No items in this Space yet.</p></div>
	{/if}

	<div class="feed" bind:this={feed}>
		{#each columns as column, index (index)}
			<div class="col">
				{#each column as entry (entry.key)}
					{#if entry.kind === 'pending'}
						<article class="card pending" aria-label={`${entry.job.title} — saving`}>
							<div class="cover">
								<CoverArt id={entry.job.id} />
								<span class="pendinglbl"><Icon name="clock" size={13} /> Saving…</span>
							</div>
							<div class="body">
								<h3>{pendingTitle(entry.job)}</h3>
								<p class="sub">
									<span>{entry.job.source}</span><span>· {pendingAge(entry.job.createdAt)}</span>
								</p>
								<p class="more">Saving. It will finish on its own.</p>
							</div>
						</article>
					{:else}
						<div
							class="cardwrap"
							role="group"
							onpointerdown={(event) => startPress(event, entry.item.id)}
							onpointerup={cancelPress}
							onpointercancel={cancelPress}
							onpointermove={cancelPress}
							onclickcapture={(event) => {
								const target = event.target as Element | null;
								if (selecting && !target?.closest('.pickbtn')) {
									// Cancel the anchor's navigation, but let a click on the
									// pick button reach its own handler.
									event.preventDefault();
									return;
								}
								if (suppressClick) {
									event.preventDefault();
									event.stopPropagation();
									suppressClick = false;
								}
							}}
						>
							<Card item={entry.item} />
							{#if selecting}
								<button
									class="pickbtn"
									class:on={selected.has(entry.item.id)}
									type="button"
									aria-pressed={selected.has(entry.item.id)}
									aria-label={`Select ${entry.item.title || entry.item.url || 'item'}`}
									onclick={(event) => {
										event.preventDefault();
										event.stopPropagation();
										togglePick(entry.item.id);
									}}
								></button>
							{/if}
						</div>
					{/if}
				{/each}
			</div>
		{/each}
	</div>

	{#if next}
		<div class="more-row">
			<button class="btn" onclick={loadMore} disabled={loadingMore}>
				{loadingMore ? 'Loading…' : 'Load more'}
			</button>
		</div>
	{/if}

	{#if selecting}
		<div class="bulkbar glass" role="region" aria-label="Bulk actions">
			<span class="bulkcount">{selected.size} selected</span>
			{#if bulkProblem}<span class="bulkproblem" role="alert">{bulkProblem}</span>{/if}
			<button class="btn sm" type="button" disabled={!selected.size || bulkBusy} onclick={() => runBulk('delete')}>
				Delete
			</button>
			<form
				class="bulk-tag"
				onsubmit={(event) => {
					event.preventDefault();
					if (bulkTag.trim()) void runBulk('tag', { tags: [bulkTag.trim()] });
				}}
			>
				<input class="input sm" bind:value={bulkTag} placeholder="Tag…" aria-label="Tag the selected items" />
				<button class="btn sm" type="submit" disabled={!selected.size || bulkBusy || !bulkTag.trim()}>Tag</button>
			</form>
			<select class="input sm" bind:value={bulkSpace} aria-label="Add to Space">
				<option value="">Add to Space…</option>
				{#each manualSpaces as space (space.id)}
					<option value={space.id}>{space.name}</option>
				{/each}
			</select>
			<button
				class="btn sm"
				type="button"
				disabled={!selected.size || bulkBusy || !bulkSpace}
				onclick={() => runBulk('add-to-space', { spaceId: bulkSpace })}
			>
				Add
			</button>
			<button class="btn sm" type="button" disabled={!selected.size || bulkBusy} onclick={() => runBulk('refresh')}>
				Refresh
			</button>
			<button class="btn sm ghost" type="button" onclick={toggleSelecting}>Done</button>
		</div>
	{/if}

	<SearchBar />

	<button class="fab" type="button" aria-label="Save" onclick={() => (composing = true)}>
		<Icon name="plus" size={26} />
	</button>
{/if}

{#if composing}
	<Composer onclose={() => (composing = false)} onsaved={saved} />
{/if}

{#if toast}
	<div class="toast" role="status">{toast}</div>
{/if}
