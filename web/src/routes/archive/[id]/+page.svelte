<script lang="ts">
	// The archive viewer (phase 11): the screenshot first, the sandboxed HTML on
	// demand, and explicit downloads. Archived HTML is untrusted markup rendered
	// on R2's own origin; it only ever appears inside an iframe with an empty
	// sandbox attribute (no scripts, no same-origin), never in this page.
	import { untrack } from 'svelte';
	import { page } from '$app/state';

	import { api, isApiError, type ArchiveResponse } from '#lib/api';

	import Icon from '../../../lib/components/Icon.svelte';

	const id = $derived(page.params.id ?? '');

	let loading = $state(true);
	let problem = $state<string | null>(null);
	let info = $state<ArchiveResponse | null>(null);
	let showArchive = $state(false);
	let screenshotFailed = $state(false);

	function message(error: unknown): string {
		if (isApiError(error)) return error.message;
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	async function load(itemId: string) {
		loading = true;
		problem = null;
		info = null;
		showArchive = false;
		screenshotFailed = false;
		try {
			info = await api.items.archive(itemId);
		} catch (error) {
			problem = message(error);
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		const itemId = id;
		if (!itemId) return;
		untrack(() => void load(itemId));
	});

	const base = $derived(`/api/items/${encodeURIComponent(id)}/archive`);
	const htmlURL = $derived(`${base}/html`);
	const htmlDownloadURL = $derived(`${base}/html?download=1`);
	const screenshotURL = $derived(`${base}/screenshot`);
	const pdfURL = $derived(`${base}/pdf?download=1`);
</script>

<svelte:head>
	<title>{info?.item.title || 'Archive'} — Harbor</title>
</svelte:head>

<div class="reader-page archive-page">
	<p class="breadcrumb">
		{#if info}
			<a href={`/item/${info.item.id}`}><Icon name="arrow-left" size={15} /> Item</a>
		{:else}
			<a href="/"><Icon name="arrow-left" size={15} /> Library</a>
		{/if}
	</p>

	{#if loading}
		<div class="empty"><p class="muted">Opening the archive…</p></div>
	{:else if problem}
		<div class="empty">
			<h3>{problem}</h3>
			<a class="btn" href="/">Back to the library</a>
		</div>
	{:else if info}
		<header class="reader-head">
			<h1 class="reader-title">{info.item.title || 'Archive'}</h1>
			<div class="metaline">
				{#if info.item.url}
					<a class="item-source" href={info.item.url} target="_blank" rel="noreferrer">
						Original page <Icon name="external-link" size={13} />
					</a>
					<i class="dot"></i>
				{/if}
				{#if info.updatedAt}
					<span>Archived {new Date(info.updatedAt).toLocaleDateString()}</span>
				{/if}
			</div>
		</header>

		{#if !info.available}
			<div class="empty">
				<h3>No archive yet</h3>
				<p>This item has not been archived. It will be saved once the browser has read the page.</p>
			</div>
		{:else}
			<div class="archive-actions">
				{#if info.html}
					<button class="btn" type="button" aria-pressed={showArchive} onclick={() => (showArchive = !showArchive)}>
						<Icon name="book" size={15} />
						{showArchive ? 'Hide archived page' : 'View archive'}
					</button>
					<a class="btn" href={htmlDownloadURL}>
						<Icon name="file-text" size={15} /> Download HTML
					</a>
				{/if}
				<a class="btn" href={pdfURL}>
					<Icon name="file-text" size={15} /> Download PDF
				</a>
			</div>

			{#if info.screenshot && !screenshotFailed}
				<img
					class="archive-shot"
					src={screenshotURL}
					alt={`Screenshot of ${info.item.title || 'the archived page'}`}
					onerror={() => (screenshotFailed = true)}
				/>
			{/if}

			{#if showArchive && info.html}
				<!-- sandbox="" is the security boundary: no scripts, no same-origin. -->
				<iframe
					class="archive-frame"
					title="Archived page"
					sandbox=""
					src={htmlURL}
					loading="lazy"
				></iframe>
			{/if}
		{/if}
	{/if}
</div>

<style>
	.archive-page {
		padding-bottom: 48px;
	}
	.archive-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		margin: 4px 0 18px;
	}
	.archive-shot {
		display: block;
		width: 100%;
		max-width: 960px;
		height: auto;
		border-radius: var(--r-m);
		margin-bottom: 18px;
	}
	.archive-frame {
		display: block;
		width: 100%;
		max-width: 960px;
		height: min(75vh, 720px);
		border: 1px solid var(--line);
		border-radius: var(--r-m);
		background: #fff;
	}
</style>
