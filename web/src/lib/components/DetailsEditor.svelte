<script lang="ts">
	// The fields with no other home on the item page: the link, the summary and the
	// two dates (plans/16). They open on request so the page stays quiet, and the
	// Save button is there for as long as the form is.
	import { api, isApiError, type Item } from '#lib/api';
	import { fromLocalInput, sameMinute, toLocalInput } from '#lib/dates';

	let {
		item,
		onsaved
	}: {
		item: Item;
		onsaved: (next: Item, message: string) => void;
	} = $props();

	let open = $state(false);
	let saving = $state(false);
	let problem = $state<string | null>(null);

	let url = $state('');
	let summary = $state('');
	let createdAt = $state('');
	let savedAt = $state('');

	const summaryEdited = $derived(item.edited?.includes('summary') ?? false);

	function fill() {
		url = item.url ?? '';
		summary = item.summary;
		createdAt = toLocalInput(item.createdAt);
		savedAt = toLocalInput(item.savedAt);
		problem = null;
	}

	function begin() {
		fill();
		open = true;
	}

	function why(error: unknown): string {
		if (isApiError(error)) return error.message;
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	// Only what moved is sent, so saving the form never marks a field as edited
	// that the person did not touch.
	function changes() {
		const patch: Record<string, string> = {};
		const link = url.trim();
		if (link && link !== (item.url ?? '')) patch.url = link;
		if (summary !== item.summary) patch.summary = summary;
		if (!sameMinute(createdAt, item.createdAt)) {
			const iso = fromLocalInput(createdAt);
			if (iso) patch.createdAt = iso;
		}
		if (!sameMinute(savedAt, item.savedAt)) {
			const iso = fromLocalInput(savedAt);
			if (iso) patch.savedAt = iso;
		}
		return patch;
	}

	const dirty = $derived(open && Object.keys(changes()).length > 0);

	async function save() {
		if (saving) return;
		const patch = changes();
		if (Object.keys(patch).length === 0) {
			open = false;
			return;
		}
		saving = true;
		problem = null;
		try {
			const answer = await api.items.update(item.id, patch);
			open = false;
			const moved = answer.adjusted ?? [];
			const extra = moved.length
				? ` The ${moved.includes('savedAt') ? 'saved' : 'original'} date moved with it, so the original is never after the save.`
				: '';
			onsaved(answer.item, `Details saved.${extra}`);
		} catch (error) {
			problem = why(error); // what was typed stays in the form
		} finally {
			saving = false;
		}
	}

	async function resetSummary() {
		if (saving) return;
		saving = true;
		problem = null;
		try {
			const answer = await api.items.update(item.id, { reset: ['summary'] });
			open = false;
			onsaved(answer.item, "The summary will be rewritten the next time the page is read.");
		} catch (error) {
			problem = why(error);
		} finally {
			saving = false;
		}
	}
</script>

<div class="details-editor">
	{#if !open}
		<button class="btn sm ghost" type="button" onclick={begin}>Edit details</button>
	{:else}
		<form
			class="details-form"
			onsubmit={(event) => {
				event.preventDefault();
				void save();
			}}
		>
			{#if item.url !== null}
				<label class="field">
					<span class="note-label">Link</span>
					<input class="input" type="url" bind:value={url} aria-label="Link" />
				</label>
			{/if}
			<label class="field">
				<span class="note-label">Summary</span>
				<textarea class="ta" rows="4" bind:value={summary} aria-label="Summary"></textarea>
				{#if summaryEdited}
					<span class="hint">
						You wrote this one.
						<button class="linkbtn" type="button" onclick={resetSummary} disabled={saving}>
							Reset to the model's version
						</button>
					</span>
				{/if}
			</label>
			<label class="field">
				<span class="note-label">Original date</span>
				<input class="input" type="datetime-local" bind:value={createdAt} aria-label="Original date" />
			</label>
			<label class="field">
				<span class="note-label">Saved date</span>
				<input class="input" type="datetime-local" bind:value={savedAt} aria-label="Saved date" />
			</label>
			<p class="hint">
				The saved date is what the library sorts by. Saving the same link again updates it; the
				original date stays.
			</p>
			{#if problem}<p class="hint" role="alert">{problem}</p>{/if}
			<div class="actions">
				<button class="btn pri" type="submit" disabled={saving}>
					{saving ? 'Saving…' : 'Save details'}
				</button>
				<button class="btn ghost" type="button" onclick={() => (open = false)} disabled={saving}>
					Cancel
				</button>
				{#if dirty}<span class="hint">Unsaved changes</span>{/if}
			</div>
		</form>
	{/if}
</div>
