<script lang="ts">
	// Change, restore or remove an item's picture (plans/16). The picture is the
	// person's to choose: an upload, a pasted image address, the page's own, or
	// none, which shows the painted cover.
	import { api, isApiError, type Item } from '#lib/api';

	let {
		item,
		onchange,
		onproblem
	}: {
		item: Item;
		onchange: (next: Item, message: string) => void;
		onproblem: (message: string) => void;
	} = $props();

	let busy = $state(false);
	let pasting = $state(false);
	let address = $state('');
	let fileEl = $state<HTMLInputElement | null>(null);

	const source = $derived(item.coverSource ?? 'page');
	// Using the page's own picture only means something once it was replaced or
	// removed; Remove only means something while there is a picture to remove.
	const canRestore = $derived(source !== 'page');
	const canRemove = $derived(source === 'custom' || (source === 'page' && Boolean(item.cover)));

	function why(error: unknown): string {
		if (isApiError(error)) return error.message;
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	async function run(work: () => Promise<{ item: Item }>, done: string) {
		if (busy) return;
		busy = true;
		try {
			const answer = await work();
			pasting = false;
			address = '';
			onchange(answer.item, done);
		} catch (error) {
			onproblem(why(error));
		} finally {
			busy = false;
		}
	}

	function chosen(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		input.value = '';
		if (file) void run(() => api.items.setCover(item.id, file), 'Picture changed.');
	}
</script>

<div class="picture-controls" role="group" aria-label="Picture">
	<button class="btn sm" type="button" disabled={busy} onclick={() => fileEl?.click()}>
		Change picture
	</button>
	<input
		bind:this={fileEl}
		class="sr"
		type="file"
		accept="image/png,image/jpeg,image/gif,image/webp,image/avif"
		aria-label="Choose a picture to upload"
		onchange={chosen}
	/>
	<button
		class="btn sm ghost"
		type="button"
		aria-expanded={pasting}
		disabled={busy}
		onclick={() => (pasting = !pasting)}
	>
		Use an image address
	</button>
	{#if canRestore}
		<button
			class="btn sm ghost"
			type="button"
			disabled={busy}
			onclick={() => run(() => api.items.update(item.id, { coverSource: 'page' }), "The page's picture is back.")}
		>
			Use the page's picture
		</button>
	{/if}
	{#if canRemove}
		<button
			class="btn sm ghost"
			type="button"
			disabled={busy}
			onclick={() => run(() => api.items.removeCover(item.id), 'Picture removed.')}
		>
			Remove
		</button>
	{/if}
	{#if pasting}
		<form
			class="picture-address"
			onsubmit={(event) => {
				event.preventDefault();
				const url = address.trim();
				if (url) void run(() => api.items.setCover(item.id, { url }), 'Picture changed.');
			}}
		>
			<input
				class="input sm"
				type="url"
				bind:value={address}
				placeholder="https://…/picture.jpg"
				aria-label="Image address"
			/>
			<button class="btn sm" type="submit" disabled={busy || !address.trim()}>Use it</button>
		</form>
	{/if}
</div>
