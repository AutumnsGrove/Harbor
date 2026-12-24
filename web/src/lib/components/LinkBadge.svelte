<script lang="ts">
	// The link-rot badge shared by cards and the item page (plans/11):
	// dead (amber), paywalled (amber, the classifier's is_paywalled), error
	// (amber but quieter, because a transient check failure is not a verdict
	// about the page). The caller supplies the pill/flag class and any icon.
	import type { Item } from '#lib/api';

	import Icon from './Icon.svelte';

	let {
		item,
		class: className = '',
		icon = ''
	}: { item: Pick<Item, 'linkStatus' | 'paywalled'>; class?: string; icon?: string } = $props();

	const badge = $derived(
		item.linkStatus === 'dead'
			? { key: 'dead', label: 'Link dead' }
			: item.paywalled
				? { key: 'paywalled', label: 'Paywalled' }
				: item.linkStatus === 'error'
					? { key: 'error', label: "Couldn't check" }
					: null
	);
</script>

{#if badge}
	<span class="link-badge {badge.key} {className}" data-badge={badge.key}>
		{#if icon}<Icon name={icon} size={13} />{/if}{badge.label}
	</span>
{/if}
