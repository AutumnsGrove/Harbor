<script lang="ts">
	// The painted cover for a save with no picture (plans/15). Inline SVG: no
	// bitmap, no request, no font. Decorative — the title next to it carries the
	// meaning, and the body already says what kind of thing this is.
	import { seedOf } from '#lib/art';
	import { feelFor } from '#lib/feel';
	import { feelInner } from '#lib/feelArt';

	let { id, coverFeel }: { id: string; coverFeel?: string | null } = $props();
	const uid = $props.id();
	const feel = $derived(feelFor({ id, coverFeel }));
	const inner = $derived(feelInner(feel, seedOf(id), `art-${uid}`));
</script>

<svg
	class="coverart"
	viewBox="0 0 240 150"
	preserveAspectRatio="xMidYMid slice"
	aria-hidden="true"
	data-feel={feel}
>
	{@html inner}
</svg>
