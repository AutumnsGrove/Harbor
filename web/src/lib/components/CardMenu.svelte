<script lang="ts">
	// The card's quick menu (plans/16): today one entry, Rename. It sits beside the
	// card rather than inside it, because a card is a link and a button cannot live
	// in one. A failed rename keeps what was typed and says why.
	import { api, isApiError, type Item } from '#lib/api';

	import Icon from './Icon.svelte';

	let { item, onrenamed }: { item: Item; onrenamed: (next: Item) => void } = $props();

	let open = $state(false);
	let renaming = $state(false);
	let saving = $state(false);
	let title = $state('');
	let problem = $state<string | null>(null);

	function begin() {
		title = item.title;
		problem = null;
		renaming = true;
		open = false;
	}

	function cancel() {
		renaming = false;
		problem = null;
	}

	async function save() {
		const next = title.trim();
		if (saving) return;
		if (next === item.title) {
			cancel();
			return;
		}
		saving = true;
		problem = null;
		try {
			const answer = await api.items.update(item.id, { title: next });
			renaming = false;
			onrenamed(answer.item);
		} catch (error) {
			problem = isApiError(error) ? error.message : 'Could not rename. Try again.';
		} finally {
			saving = false;
		}
	}
</script>

<div class="cardmenu">
	<button
		class="cardmenu-btn"
		type="button"
		aria-label={`Options for ${item.title || 'this item'}`}
		aria-haspopup="menu"
		aria-expanded={open}
		onclick={() => (open = !open)}
	>
		<Icon name="pencil" size={14} />
	</button>
	{#if open}
		<div class="cardmenu-list" role="menu">
			<button class="cardmenu-item" type="button" role="menuitem" onclick={begin}>Rename</button>
		</div>
	{/if}
</div>

{#if renaming}
	<form
		class="cardrename glass"
		onsubmit={(event) => {
			event.preventDefault();
			void save();
		}}
	>
		<!-- svelte-ignore a11y_autofocus -->
		<input
			class="input sm"
			bind:value={title}
			aria-label="New title"
			onkeydown={(event) => event.key === 'Escape' && cancel()}
			autofocus
		/>
		<button class="btn sm pri" type="submit" disabled={saving}>{saving ? 'Saving…' : 'Save'}</button>
		<button class="btn sm ghost" type="button" onclick={cancel} disabled={saving}>Cancel</button>
		{#if problem}<p class="hint" role="alert">{problem}</p>{/if}
	</form>
{/if}
