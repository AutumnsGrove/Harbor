<script lang="ts">
	import '../app.css';

	import { page } from '$app/state';

	import Wordmark from '../lib/components/Wordmark.svelte';

	let { children } = $props();

	const onSettings = $derived(page.url.pathname.startsWith('/settings'));
</script>

<div class="app">
	<header class="top">
		<a class="brand" href="/" aria-label="Harbor, home"><Wordmark size={24} /></a>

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
