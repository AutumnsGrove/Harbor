<script lang="ts">
	// The hazard (plans/14-quiet-chrome.md): a button that exists only while
	// there are undismissed failures. Zero failures, nothing rendered at all.
	import { onMount } from 'svelte';

	import { attention, refreshAttention } from '#lib/attention.svelte';

	import Icon from './Icon.svelte';

	onMount(() => {
		void refreshAttention();
	});
</script>

{#if attention.total > 0}
	<a
		class="ibtn hz"
		href="/needs-attention"
		aria-label={`Needs attention: ${attention.total} save${attention.total === 1 ? '' : 's'}`}
		title="Needs attention"
	>
		<Icon name="alert" size={18} />
		<span class="hz-count num">{attention.total}</span>
	</a>
{/if}
