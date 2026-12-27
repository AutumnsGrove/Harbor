<script lang="ts">
	// Uploaded pictures attached to an item (plans/17): a small gallery with a
	// button to add more. The cover is separate — this adds files to the item.
	import { api, isApiError, type Item } from '#lib/api';

	import Icon from './Icon.svelte';

	let {
		item,
		onchange,
		onproblem
	}: {
		item: Item;
		onchange: (next: Item, message: string) => void;
		onproblem: (text: string) => void;
	} = $props();

	let busy = $state(false);
	let fileEl = $state<HTMLInputElement | null>(null);
	const media = $derived(item.media ?? []);

	function why(error: unknown): string {
		if (isApiError(error)) return error.message;
		return error instanceof Error ? error.message : 'Could not add that picture.';
	}

	async function upload(chosen: File[]) {
		if (chosen.length === 0 || busy) return;
		busy = true;
		try {
			const answer = await api.items.addMedia(item.id, chosen);
			onchange(answer.item, chosen.length === 1 ? 'Picture added.' : `${chosen.length} pictures added.`);
		} catch (error) {
			onproblem(why(error));
		} finally {
			busy = false;
		}
	}

	function chosen(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const files = [...(input.files ?? [])];
		input.value = '';
		if (files.length) void upload(files);
	}
</script>

{#if media.length > 0}
	<section class="sec media-section">
		<div class="eyebrow">Pictures</div>
		<div class="media-grid">
			{#each media as m (m.id)}
				<a class="media-item" href={m.url} target="_blank" rel="noreferrer">
					<img
						src={m.thumbUrl}
						alt={m.filename || 'Attached picture'}
						loading="lazy"
						width={m.width}
						height={m.height}
					/>
				</a>
			{/each}
		</div>
	</section>
{/if}

<div class="media-actions" role="group" aria-label="Add pictures">
	<input
		bind:this={fileEl}
		class="sr"
		type="file"
		accept="image/png,image/jpeg,image/gif,image/webp"
		multiple
		aria-label="Choose pictures to add"
		onchange={chosen}
	/>
	<button class="btn sm ghost" type="button" disabled={busy} onclick={() => fileEl?.click()}>
		<Icon name="image" size={15} />
		{busy ? 'Adding…' : 'Add images'}
	</button>
</div>
