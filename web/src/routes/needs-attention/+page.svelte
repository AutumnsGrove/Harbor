<script lang="ts">
	// Needs attention (plans/14-quiet-chrome.md): the page failures live on now
	// that the feed never renders them inline. Per-row Retry and Dismiss, Retry
	// all / Dismiss all, and the hazard disappears when nothing is waiting.
	import { onMount } from 'svelte';

	import { api, isApiError, type Item } from '#lib/api';
	import { refreshAttention } from '#lib/attention.svelte';

	import Icon from '../../lib/components/Icon.svelte';

	let items = $state<Item[]>([]);
	let total = $state(0);
	let loading = $state(true);
	let problem = $state<string | null>(null);
	let busy = $state<string | null>(null);
	let notice = $state<string | null>(null);
	let pendingGone = $state(false);

	function message(error: unknown): string {
		if (isApiError(error)) return error.message;
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	function since(iso: string): string {
		const then = new Date(iso).getTime();
		if (Number.isNaN(then)) return '';
		const days = Math.floor((Date.now() - then) / 86_400_000);
		if (days <= 0) return 'today';
		if (days === 1) return 'yesterday';
		return `${days} days ago`;
	}

	async function load() {
		try {
			const answer = await api.attention.list();
			items = answer.items;
			total = answer.total;
			problem = null;
		} catch (error) {
			problem = message(error);
		} finally {
			loading = false;
		}
		await refreshAttention();
	}

	onMount(() => {
		void load();
		// The "new saves are not arriving" warning lives in the attention family
		// now, not above the feed.
		api.pending
			.list()
			.then(() => (pendingGone = false))
			.catch(() => (pendingGone = true));
	});

	async function retry(item: Item) {
		if (busy) return;
		busy = item.id;
		problem = null;
		try {
			await api.items.retry(item.id);
			notice = 'Retrying. It will leave the queue in a minute or so.';
			await load();
		} catch (error) {
			problem = message(error);
		} finally {
			busy = null;
		}
	}

	async function dismiss(item: Item) {
		if (busy) return;
		busy = item.id;
		problem = null;
		try {
			await api.attention.dismiss(item.id);
			notice = 'Dismissed. It stays in the library.';
			await load();
		} catch (error) {
			problem = message(error);
		} finally {
			busy = null;
		}
	}

	async function retryAll() {
		if (busy) return;
		busy = 'all';
		problem = null;
		try {
			const answer = await api.attention.retryAll();
			notice =
				answer.remaining > 0
					? `Retrying ${answer.retried}. ${answer.remaining} still waiting — press again for the next batch.`
					: `Retrying ${answer.retried}. ${answer.retried === 1 ? 'It' : 'They'} will leave the queue in a minute or so.`;
			await load();
		} catch (error) {
			problem = message(error);
		} finally {
			busy = null;
		}
	}

	async function dismissAll() {
		if (busy) return;
		busy = 'all';
		problem = null;
		try {
			const answer = await api.attention.dismissAll();
			notice = `Dismissed ${answer.dismissed}. They stay in the library.`;
			await load();
		} catch (error) {
			problem = message(error);
		} finally {
			busy = null;
		}
	}
</script>

<svelte:head>
	<title>Needs attention — Harbor</title>
</svelte:head>

<div class="attention-page">
	<a class="crumb-back" href="/"><Icon name="arrow-left" size={14} /> Library</a>
	<h1 class="h1">Needs attention</h1>
	<p class="lead">
		A save never fails. These were saved, but Harbor could not read the page for them: the link,
		your note and any images are safe, only the title, summary and tags are missing. Retry, or
		dismiss the ones you do not care about.
	</p>

	{#if pendingGone}
		<p class="pending-note" role="status">
			<Icon name="alert" size={14} /> New saves are not arriving right now. Anything already in the
			library is fine.
		</p>
	{/if}

	{#if problem}
		<div class="callout amb banner" role="alert">
			<Icon name="alert" size={16} />
			<span>{problem}</span>
		</div>
	{/if}
	{#if notice}<p class="hint attention-notice" role="status">{notice}</p>{/if}

	{#if loading}
		<p class="hint" role="status">Reading the list…</p>
	{:else if items.length === 0}
		<div class="empty">
			<h3>Nothing needs attention.</h3>
			<p>
				Saves Harbor cannot read wait here with a one-tap retry. While this page is empty the
				hazard on the library bar is gone too.
			</p>
		</div>
	{:else}
		<div class="panel attn-panel">
			<div class="attn-top">
				<span class="muted grow">{total} save{total === 1 ? '' : 's'} waiting</span>
				{#if total > 1}
					<span class="attn-acts">
						<button class="btn sm" type="button" disabled={busy === 'all'} onclick={retryAll}>
							<Icon name="refresh" size={14} /> Retry all
						</button>
						<button class="btn sm ghost" type="button" disabled={busy === 'all'} onclick={dismissAll}>
							Dismiss all
						</button>
					</span>
				{/if}
			</div>
			{#each items as entry (entry.id)}
				<div class="attn-row">
					<div class="grow">
						<a class="attn-title" href={`/item/${entry.id}`}>
							{entry.title || entry.url || 'Untitled note'}
						</a>
						{#if entry.url}<div class="attn-sub dim">{entry.url}</div>{/if}
						<div class="attn-sub">
							Could not read the page · tried {entry.attempts ?? 1} time{(entry.attempts ?? 1) === 1
								? ''
								: 's'} · saved {since(entry.savedAt)} · via {entry.source}
						</div>
					</div>
					<div class="attn-acts">
						<button class="btn sm" type="button" disabled={busy === entry.id} onclick={() => retry(entry)}>
							<Icon name="refresh" size={14} /> Retry
						</button>
						<button class="btn sm ghost" type="button" disabled={busy === entry.id} onclick={() => dismiss(entry)}>
							Dismiss
						</button>
					</div>
				</div>
			{/each}
			{#if total > items.length}
				<p class="hint attn-more">Showing the newest {items.length} of {total}.</p>
			{/if}
		</div>
	{/if}

	<p class="hint attention-hint">
		A dismissed save leaves this list and the count, and stays in the library. Retrying one later
		from its item page brings it back here if it fails again.
	</p>
</div>
