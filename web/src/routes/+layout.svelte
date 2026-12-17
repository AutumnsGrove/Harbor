<script lang="ts">
	import '../app.css';

	import { onMount } from 'svelte';
	import { page } from '$app/state';

	import { COLUMNS_EVENT, readColumns } from '#lib/columns';
	import { closeDrawer, shelf } from '#lib/shelf.svelte';

	import AttentionButton from '../lib/components/AttentionButton.svelte';
	import Icon from '../lib/components/Icon.svelte';
	import SpaceList from '../lib/components/SpaceList.svelte';
	import Wordmark from '../lib/components/Wordmark.svelte';

	let { children } = $props();

	const onSettings = $derived(page.url.pathname.startsWith('/settings'));
	// Phone Home and the phone Spaces screen render their own top row; the shell
	// bar is hidden on those by CSS and shown everywhere else.
	const ownBar = $derived(page.url.pathname === '/' || page.url.pathname === '/spaces');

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

	// The drawer (plans/14-quiet-chrome.md): closed on every load, closes on any
	// navigation out of it, on Escape and on a click outside it and its toggle.
	$effect(() => {
		void page.url.pathname;
		shelf.sidebarOpen = false;
	});
	$effect(() => {
		if (!shelf.sidebarOpen) return;
		function onKey(event: KeyboardEvent) {
			if (event.key === 'Escape') closeDrawer();
		}
		function onClick(event: MouseEvent) {
			const target = event.target as Element | null;
			if (target?.closest('.drawer') || target?.closest('[data-shelf-toggle]')) return;
			closeDrawer();
		}
		window.addEventListener('keydown', onKey);
		document.addEventListener('click', onClick);
		return () => {
			window.removeEventListener('keydown', onKey);
			document.removeEventListener('click', onClick);
		};
	});
</script>

<div class="app" class:ownbar={ownBar} style:--cols-mobile={columns.mobile} style:--cols-wide={columns.wide}>
	<header class="top">
		<button
			class="ibtn shelf-toggle"
			type="button"
			data-shelf-toggle
			aria-label="Spaces"
			aria-pressed={shelf.sidebarOpen}
			title="Spaces"
			onclick={() => (shelf.sidebarOpen = !shelf.sidebarOpen)}
		>
			<Icon name="panel-left" size={18} />
		</button>
		<a class="brand" href="/" aria-label="Harbor, home">
			<img class="brand-icon" src="/favicon.svg" alt="" width="28" height="28" />
			<Wordmark size={24} />
		</a>
		<span class="sp"></span>
		<AttentionButton />
		<a class="ibtn" href="/settings" aria-label="Settings" title="Settings" aria-current={onSettings ? 'page' : undefined}>
			<Icon name="settings" size={18} />
		</a>
	</header>

	{#if shelf.sidebarOpen}
		<div class="drawer glass" role="dialog" aria-label="Spaces">
			<div class="drawer-head">
				<span class="eyebrow">Spaces</span>
				<span class="sp"></span>
				<button class="ibtn plain sm" type="button" aria-label="Close spaces" onclick={closeDrawer}>
					<Icon name="x" size={15} />
				</button>
			</div>
			<SpaceList />
			<a class="drawer-foot" href="/settings/spaces">Manage spaces</a>
		</div>
	{/if}

	<main class="page">
		{@render children()}
	</main>
</div>
