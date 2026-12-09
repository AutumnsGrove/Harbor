<script lang="ts">
	// The quick-save page: one field, Enter saves. It posts to this origin, so it
	// needs the tailnet and carries no token; failing when the tailnet is down is
	// the design, so the failure says so plainly instead of waiting silently.
	import { onMount } from 'svelte';

	import { api, isApiError, type Item } from '#lib/api';
	import { classifyQuick } from '#lib/quick';

	import Icon from '../../lib/components/Icon.svelte';

	// `n` is the key: saving the same link twice merges into one item, so its id repeats.
	type Saved = { n: number; item: Item; merged: boolean };
	let count = 0;

	let text = $state('');
	let saving = $state(false);
	let problem = $state<string | null>(null);
	let saved = $state<Saved[]>([]);
	let field = $state<HTMLInputElement | null>(null);

	onMount(() => field?.focus());

	function failure(error: unknown): string {
		if (isApiError(error)) {
			if (error.status === 403) {
				return 'Not signed in through Tailscale. Open this page from its tailnet address.';
			}
			return error.message;
		}
		// fetch rejects with a TypeError when nothing answered at all.
		return 'Harbor did not answer. Check that Tailscale is on, then try again.';
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (saving) return;
		const parts = classifyQuick(text);
		if (!parts) {
			problem = 'Paste a link or type a note.';
			return;
		}
		saving = true;
		problem = null;
		try {
			const result = await api.items.create({ ...parts, source: 'quick' });
			saved = [{ n: ++count, item: result.item, merged: result.merged }, ...saved].slice(0, 5);
			text = '';
			field?.focus();
		} catch (error) {
			// The text stays in the field: a failed save must not eat the thought.
			problem = failure(error);
		} finally {
			saving = false;
		}
	}

	const label = (entry: Saved) => entry.item.title || entry.item.url || 'Note';
</script>

<svelte:head>
	<title>Quick save — Harbor</title>
</svelte:head>

<div class="quick">
	<form onsubmit={save} class="quick-form">
		<label class="sr" for="quick-text">Link or note</label>
		<div class="bigfield">
			<Icon name="link" size={20} />
			<input
				id="quick-text"
				bind:this={field}
				bind:value={text}
				placeholder="Paste a link or type a note"
				autocomplete="off"
				spellcheck="false"
			/>
		</div>

		{#if problem}
			<div class="callout amb" role="alert"><span>{problem}</span></div>
		{/if}

		<button class="btn pri quick-go" type="submit" disabled={saving}>
			{saving ? 'Saving…' : 'Save'}
		</button>
	</form>

	{#if saved.length > 0}
		<ul class="quick-saved" aria-label="Saved just now" aria-live="polite">
			{#each saved as entry (entry.n)}
				<li>
					<Icon name="check" size={15} />
					<span class="grow">{label(entry)}</span>
					{#if entry.merged}<span class="pill">already saved</span>{:else}<span class="pill ok">saved</span>{/if}
				</li>
			{/each}
		</ul>
	{/if}
</div>
