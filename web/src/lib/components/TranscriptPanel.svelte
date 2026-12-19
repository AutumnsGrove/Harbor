<script lang="ts">
	// A video's transcript (phase 7): collapsible, with a find box that marks
	// matches, and paragraph timestamps that open the video where they say. The
	// text is fetched only when the panel is opened, so the item payload stays
	// light; an unavailable or too-large caption outcome is one quiet line.
	import { api } from '#lib/api';
	import { highlightSegments, parseTranscript, watchLink } from '#lib/transcript';

	import Icon from './Icon.svelte';

	let {
		id,
		url,
		transcriptState,
		lang
	}: { id: string; url: string | null; transcriptState?: string; lang?: string } = $props();

	let open = $state(false);
	let loading = $state(false);
	let loaded = $state(false);
	let problem = $state<string | null>(null);
	let text = $state('');
	let query = $state('');

	const paragraphs = $derived(parseTranscript(text));
	const rendered = $derived(
		paragraphs.map((p) => ({
			at: p.at,
			label: p.label,
			segs: highlightSegments(p.text, query),
			href: p.at !== null ? watchLink(url, p.at) : null
		}))
	);

	const missing = $derived(
		transcriptState === 'unavailable'
			? 'This video has no captions to read.'
			: transcriptState === 'too_large'
				? 'This video’s captions were too large to keep.'
				: 'The transcript hasn’t been fetched yet; Harbor will try again.'
	);

	async function toggle() {
		open = !open;
		if (!open || loaded || transcriptState !== 'ok') return;
		loading = true;
		problem = null;
		try {
			const response = await api.items.transcript(id);
			text = response.text ?? '';
			loaded = true;
		} catch {
			problem = 'The transcript could not be loaded.';
		} finally {
			loading = false;
		}
	}
</script>

{#if transcriptState}
	<section class="sec transcript" aria-label="Transcript">
		{#if transcriptState === 'ok'}
			<button type="button" class="t-head" onclick={toggle} aria-expanded={open}>
				<span class="eyebrow"><Icon name="book" size={13} /> Transcript{lang ? ` · ${lang}` : ''}</span>
				<span class="dim">{open ? 'Hide' : 'Show'}</span>
			</button>
			{#if open}
				{#if loading}
					<p class="hint">Loading…</p>
				{:else if problem}
					<p class="hint" role="alert">{problem}</p>
				{:else}
					<input
						class="t-find"
						type="search"
						placeholder="Find in transcript"
						aria-label="Find in transcript"
						bind:value={query}
					/>
					<div class="t-body">
						{#each rendered as para}
							<p class="t-p">
								{#if para.label}
									{#if para.href}
										<a class="t-stamp" href={para.href} target="_blank" rel="noreferrer">{para.label}</a>
									{:else}
										<span class="t-stamp">{para.label}</span>
									{/if}
								{/if}
								{#each para.segs as seg}{#if seg.hit}<mark>{seg.text}</mark>{:else}{seg.text}{/if}{/each}
							</p>
						{/each}
					</div>
				{/if}
			{/if}
		{:else}
			<div class="eyebrow"><Icon name="book" size={13} /> Transcript</div>
			<p class="hint">{missing}</p>
		{/if}
	</section>
{/if}

<style>
	.transcript {
		margin-top: 18px;
	}
	.t-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		width: 100%;
		padding: 0;
		background: none;
		border: 0;
		color: inherit;
		cursor: pointer;
	}
	.t-find {
		width: 100%;
		margin: 10px 0 6px;
		padding: 8px 10px;
		border-radius: 10px;
		border: 1px solid var(--line);
		background: var(--surf);
		color: inherit;
		font: inherit;
	}
	.t-body {
		max-height: 340px;
		overflow-y: auto;
		margin-top: 4px;
	}
	.t-p {
		margin: 0 0 10px;
		line-height: 1.55;
	}
	.t-stamp {
		display: inline-block;
		margin-right: 8px;
		font-variant-numeric: tabular-nums;
		font-size: 0.85em;
		color: var(--acc);
		text-decoration: none;
	}
	.t-p mark {
		background: var(--hl-amber);
		color: var(--bg);
		border-radius: 3px;
		padding: 0 1px;
	}
</style>
