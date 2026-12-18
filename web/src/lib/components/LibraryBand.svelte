<script lang="ts">
	// The floating bottom band shared by the library overview screens: the
	// search pill joins the save action (and later the assistant, issue #127) in
	// one glassy band that floats above the content. Home carries it above the
	// grid; the Spaces screen carries the same band so search and saving work
	// there too (plans/14-quiet-chrome.md).
	import { band } from '#lib/band.svelte';
	import type { Item } from '#lib/api';

	import Composer from './Composer.svelte';
	import Icon from './Icon.svelte';
	import SearchBar from './SearchBar.svelte';

	let {
		onsaved
	}: {
		onsaved?: (item: Item, merged: boolean) => void;
	} = $props();

	let toast = $state<string | null>(null);
	let toastTimer: ReturnType<typeof setTimeout> | undefined;

	function say(message: string) {
		toast = message;
		clearTimeout(toastTimer);
		toastTimer = setTimeout(() => (toast = null), 4000);
	}

	function saved(item: Item, merged: boolean) {
		band.composing = false;
		say(merged ? `Merged into “${item.title || item.url}”` : 'Saved.');
		onsaved?.(item, merged);
	}
</script>

<SearchBar />

<button class="fab" type="button" aria-label="Save" onclick={() => (band.composing = true)}>
	<Icon name="plus" size={26} />
</button>

{#if band.composing}
	<Composer onclose={() => (band.composing = false)} onsaved={saved} />
{/if}

{#if toast}
	<div class="toast" role="status">{toast}</div>
{/if}
