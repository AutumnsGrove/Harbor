<script lang="ts">
	// The eight-cover picker on the item page (plans/15-something-to-look-at.md).
	// Shown only for a save with no picture — the item page decides that. One tap
	// PATCHes coverFeel; a model miss is one tap to fix.
	import { api, isApiError } from '#lib/api';
	import { FEELS, feelFor, type FeelKey } from '#lib/feel';

	import CoverArt from './CoverArt.svelte';

	let {
		id,
		coverFeel,
		onpick
	}: {
		id: string;
		coverFeel?: string | null;
		onpick?: (key: FeelKey) => void;
	} = $props();

	let saving = $state(false);
	let problem = $state<string | null>(null);
	const current = $derived(feelFor({ id, coverFeel }));

	async function pick(key: FeelKey) {
		if (saving || key === current) return;
		saving = true;
		problem = null;
		try {
			await api.items.update(id, { coverFeel: key });
			onpick?.(key);
		} catch (error) {
			problem = isApiError(error)
				? error.message
				: error instanceof Error
					? error.message
					: 'Could not save the cover.';
		} finally {
			saving = false;
		}
	}
</script>

<div class="feelpick">
	<p class="hint">
		Cover feel <span class="dim">— the model's pick for this page; click another to change it</span>
	</p>
	<div class="feelopts" role="group" aria-label="Cover feel">
		{#each FEELS as feel (feel.key)}
			<button
				type="button"
				class="feelopt"
				aria-pressed={current === feel.key}
				aria-label={feel.name}
				title={`${feel.name} — ${feel.why}`}
				disabled={saving}
				onclick={() => pick(feel.key)}
			>
				<CoverArt {id} coverFeel={feel.key} />
			</button>
		{/each}
	</div>
	{#if problem}<p class="hint feelproblem" role="alert">{problem}</p>{/if}
</div>
