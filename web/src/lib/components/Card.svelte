<script lang="ts">
	// One card in the masonry feed. The cover is the page's own og:image, proxied
	// by this origin (issue #49); a card without one wears one of the eight
	// painted cover feels (plans/15) instead of an empty box.
	import type { Item } from '#lib/api';
	import { coverRatio, seedOf } from '#lib/art';
	import { kindIcons } from '#lib/kinds';

	import CoverArt from './CoverArt.svelte';
	import Icon from './Icon.svelte';
	import LinkBadge from './LinkBadge.svelte';

	let { item }: { item: Item } = $props();

	// The item id decides the proportion, so the card and the item page it opens
	// agree, and the same seed picks the fallback feel when the model has not
	// answered yet (lib/art.ts and lib/feel.ts).
	const seed = $derived(seedOf(item.id));
	const ratio = $derived(coverRatio(item.kind, seed));

	// A cover that fails to load is never a broken image: the card tries the
	// archive screenshot next when there is one, then the painted cover.
	// `none` means the person chose the painted cover, so no screenshot either.
	let coverFailed = $state(false);
	let screenshotFailed = $state(false);
	const coverSrc = $derived(item.cover && !coverFailed ? `/api/items/${item.id}/cover?v=${item.cover}&size=card` : null);
	const screenshotSrc = $derived(
		item.hasScreenshot && item.coverSource !== 'none' && !screenshotFailed
			? `/api/items/${item.id}/archive/screenshot`
			: null
	);
	const imageSrc = $derived(coverSrc ?? screenshotSrc);

	function coverError() {
		if (coverSrc) coverFailed = true;
		else if (screenshotSrc) screenshotFailed = true;
	}

	const kindNames: Record<string, string> = {
		article: 'Article',
		product: 'Product',
		book: 'Book',
		recipe: 'Recipe',
		video: 'Video',
		tweet: 'Post',
		note: 'Note',
		image: 'Image',
		paper: 'Paper',
		podcast: 'Podcast',
		place: 'Place',
		movie: 'Movie'
	};

	const isText = $derived(item.kind === 'note' || item.kind === 'tweet');

	// A save the page would not give up is filed, not failed (issues #74, #76):
	// the card says why it is thin instead of looking like a broken fetch.
	// Walled is the site refusing this client, Link dead/paywalled/Couldn't
	// check come from LinkBadge, No text is a document that read nothing, and
	// Too large is a body past its cap — which no retry makes smaller.
	const hasLinkBadge = $derived(
		item.linkStatus === 'dead' || Boolean(item.paywalled) || item.linkStatus === 'error'
	);
	const host = $derived(hostOf(item.url));
	const age = $derived(relative(item.savedAt));
	const excerpt = $derived(firstLine(item.note || item.summary));

	function hostOf(url: string | null): string {
		if (!url) return 'In-app';
		try {
			return new URL(url).hostname.replace(/^www\./, '');
		} catch {
			return url;
		}
	}

	function firstLine(text: string): string {
		const line = text.trim().split('\n')[0] ?? '';
		return line.length > 160 ? `${line.slice(0, 157)}…` : line;
	}

	function relative(iso: string): string {
		const then = new Date(iso).getTime();
		if (Number.isNaN(then)) return '';
		const seconds = Math.max(0, Math.round((Date.now() - then) / 1000));
		if (seconds < 60) return 'now';
		const minutes = Math.round(seconds / 60);
		if (minutes < 60) return `${minutes}m`;
		const hours = Math.round(minutes / 60);
		if (hours < 24) return `${hours}h`;
		const days = Math.round(hours / 24);
		if (days < 30) return `${days}d`;
		return new Date(iso).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
	}
</script>

<a class="card" class:text={isText} href={`/item/${item.id}`} aria-label={item.title}>
	{#if isText}
		<div class="body">
			<p class="tx">{excerpt || 'Empty note'}</p>
			<p class="sub">
				<Icon name="file-text" size={13} />
				<span>{kindNames[item.kind] ?? 'Note'} · {age}</span>
				{#if item.walled}
					<span class="flag">Walled</span>
				{:else if hasLinkBadge}
					<LinkBadge {item} class="flag" />
				{:else if item.noText}
					<span class="flag">No text</span>
				{:else if item.tooLarge}
					<span class="flag">Too large</span>
				{/if}
			</p>
		</div>
	{:else}
		<div class="cover" style:--ratio={ratio}>
			{#if imageSrc}
				<img
					class="coverimg"
					src={imageSrc}
					alt=""
					width="640"
					height="400"
					loading="lazy"
					decoding="async"
					onerror={coverError}
				/>
			{:else}
				<CoverArt id={item.id} coverFeel={item.coverFeel} />
			{/if}
			{#if item.readLater}
				<span class="rl" title="Read later"><Icon name="clock" size={14} /></span>
			{/if}
		</div>
		<div class="body">
			<h3>{item.title || host}</h3>
			<p class="sub">
				<span>{host}</span><span>· {age}</span>
				{#if item.walled}
					<span class="flag">Walled</span>
				{:else if hasLinkBadge}
					<LinkBadge {item} class="flag" />
				{:else if item.noText}
					<span class="flag">No text</span>
				{:else if item.tooLarge}
					<span class="flag">Too large</span>
				{/if}
			</p>
			{#if excerpt}
				<p class="more">{excerpt}</p>
			{/if}
		</div>
	{/if}
</a>
