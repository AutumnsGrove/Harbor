<script lang="ts">
	import '../app.css';

	import { onMount } from 'svelte';
	import { page } from '$app/state';

	import { COLUMNS_EVENT, readColumns } from '#lib/columns';

	import Wordmark from '../lib/components/Wordmark.svelte';

	let { children } = $props();

	const onSettings = $derived(page.url.pathname.startsWith('/settings'));

	// The two stored column choices are published as custom properties on the app
	// shell. app.css picks the phone or wide one with its container query, and the
	// feed reads the resolved --cols back instead of knowing the breakpoints.
	let columns = $state(readColumns());

	onMount(() => {
		const sync = () => (columns = readColumns());
		sync();
		window.addEventListener(COLUMNS_EVENT, sync);
		window.addEventListener('storage', sync);
		return () => {
			window.removeEventListener(COLUMNS_EVENT, sync);
			window.removeEventListener('storage', sync);
		};
	});
</script>

<div class="app" style:--cols-mobile={columns.mobile} style:--cols-wide={columns.wide}>
	<header class="top">
		<a class="brand" href="/" aria-label="Harbor, home">
			<img class="brand-icon" src="/favicon.svg" alt="" width="28" height="28" />
			<Wordmark size={24} />
		</a>

		<!-- No search field until search exists (#107): a disabled input on the most
		     valuable strip in the app announces a later phase rather than a feature. -->
		<nav class="nav" aria-label="Main">
			<a href="/" aria-current={onSettings ? undefined : 'page'}>Library</a>
			<a href="/settings" aria-current={onSettings ? 'page' : undefined}>Settings</a>
		</nav>
	</header>

	<main class="page">
		{@render children()}
	</main>
</div>
