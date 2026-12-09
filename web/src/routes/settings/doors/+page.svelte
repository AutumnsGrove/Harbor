<script lang="ts">
	// Sources and tokens: the two public doors each have a write-only token that
	// the Worker stores hashed. Rotating shows the new one exactly once; this page
	// never keeps it past the dialog, and nothing here can read it back.
	import { onMount } from 'svelte';

	import { api, isApiError, type Door, type RotatedDoor } from '#lib/api';

	import Icon from '../../../lib/components/Icon.svelte';

	type Dialog =
		| { kind: 'rotate' | 'revoke'; door: Door }
		| { kind: 'token'; door: Door; result: RotatedDoor };

	const blurbs: Record<string, string> = {
		telegram: 'Links, text, photos, documents and albums.',
		shortcut: 'The iOS share sheet. Public, write-only, one token.'
	};

	let configured = $state(true);
	let doors = $state<Door[]>([]);
	let loaded = $state(false);
	let problem = $state<string | null>(null);
	let dialog = $state<Dialog | null>(null);
	let working = $state(false);
	let copied = $state(false);

	const quickUrl = $derived(typeof location === 'undefined' ? '/quick' : `${location.origin}/quick`);

	function message(error: unknown): string {
		if (isApiError(error)) {
			if (error.status === 403) {
				return 'Not signed in through Tailscale. Open Harbor from its tailnet address.';
			}
			return error.message;
		}
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	async function load() {
		try {
			const answer = await api.doors.list();
			configured = answer.configured;
			doors = answer.doors;
			problem = null;
		} catch (error) {
			problem = message(error);
		} finally {
			loaded = true;
		}
	}

	function when(iso: string | null): string {
		if (!iso) return 'never';
		return new Date(iso).toLocaleString(undefined, {
			month: 'short',
			day: 'numeric',
			hour: '2-digit',
			minute: '2-digit'
		});
	}

	async function confirm() {
		if (!dialog || dialog.kind === 'token' || working) return;
		const { kind, door } = dialog;
		working = true;
		try {
			if (kind === 'revoke') {
				await api.doors.revoke(door.id);
				dialog = null;
			} else {
				// The plaintext lives only in this dialog's state.
				dialog = { kind: 'token', door, result: await api.doors.rotate(door.id) };
				copied = false;
			}
			problem = null;
		} catch (error) {
			dialog = null;
			problem = message(error);
		} finally {
			working = false;
		}
		// After the dialog is usable: the refresh must not hold its buttons.
		await load();
	}

	async function copy(text: string) {
		try {
			await navigator.clipboard.writeText(text);
			copied = true;
		} catch {
			// Clipboard is unavailable on plain http; the token is selectable instead.
			copied = false;
		}
	}

	function close() {
		if (!working) dialog = null;
	}

	onMount(() => void load());
</script>

<svelte:head>
	<title>Sources and tokens — Harbor</title>
</svelte:head>

<svelte:window onkeydown={(event) => event.key === 'Escape' && close()} />

<p class="breadcrumb">
	<a href="/settings"><Icon name="arrow-left" size={15} /> Settings</a>
</p>

<header class="pagehead tight">
	<h1 class="h1 compact">Sources and tokens</h1>
	<p class="lead">
		The two public doors have their own write-only token, stored hashed. A leaked token can add junk.
		It cannot read or delete anything. Rotate one without touching the other. The tailnet pages carry
		no token at all.
	</p>
</header>

<div class="stack spaced">
	{#if problem}
		<div class="callout amb" role="status"><span>{problem}</span></div>
	{/if}

	{#if loaded && !configured}
		<div class="callout"><span>No Worker is connected, so there are no public doors to manage.</span></div>
	{/if}

	{#each doors as door (door.id)}
		<section class="panel door" aria-label={door.label}>
			<div class="row wrap">
				<div class="grow">
					<h2 class="h3">{door.label}</h2>
					<p class="note">{blurbs[door.id] ?? ''}</p>
				</div>
				{#if door.state === 'active'}
					<span class="pill ok"><Icon name="check" size={13} /> Active</span>
				{:else if door.state === 'revoked'}
					<span class="pill amb">Revoked</span>
				{:else}
					<span class="pill">Not set up</span>
				{/if}
			</div>
			<div class="row wrap door-foot">
				<span class="note">Last used {when(door.lastSeenAt)}</span>
				<span class="sp"></span>
				<button class="btn sm" onclick={() => (dialog = { kind: 'rotate', door })}>
					<Icon name="refresh" size={15} />
					{door.state === 'active' ? 'Rotate' : 'Create a token'}
				</button>
				{#if door.state === 'active'}
					<button class="btn sm danger" onclick={() => (dialog = { kind: 'revoke', door })}>Revoke</button>
				{/if}
			</div>
		</section>
	{/each}

	<section class="panel">
		<h2 class="h3">Tailnet-only pages</h2>
		<p class="note">
			These post straight to this Harbor and need the VPN. No token is stored or sent, because the
			tailnet is the gate.
		</p>
		<div class="stack">
			<div>
				<div class="lab">Quick-save page</div>
				<div class="tokenbox">
					<span class="code">{quickUrl}</span>
					<button class="btn sm" onclick={() => copy(quickUrl)} aria-label="Copy the quick-save address">
						<Icon name="copy" size={15} /> Copy
					</button>
				</div>
			</div>
			<div>
				<div class="lab">Android share target</div>
				<p class="note">
					Install Harbor as an app from the browser menu and it appears in the share sheet. iOS has no
					share target, which is what the Shortcut is for.
				</p>
			</div>
			<p class="hint">There is no offline copy, so the tailnet has to be up.</p>
		</div>
	</section>
</div>

{#if dialog}
	<!-- svelte-ignore a11y_click_events_have_key_events -->
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div class="scrim" role="presentation" onclick={close}>
		<div
			class="modal"
			role="dialog"
			aria-modal="true"
			tabindex="-1"
			aria-labelledby="door-dialog"
			onclick={(event) => event.stopPropagation()}
		>
			{#if dialog.kind === 'token'}
				<h2 class="h2" id="door-dialog">New token for {dialog.door.label}</h2>
				<p class="note">
					Copy it now. Harbor keeps only a hash, so this is the one time it is shown. The old token
					stops working immediately.
				</p>
				<div class="tokenbox">
					<span class="code" data-testid="new-token">{dialog.result.token}</span>
					<button class="btn sm" onclick={() => copy(dialog?.kind === 'token' ? dialog.result.token : '')}>
						<Icon name={copied ? 'check' : 'copy'} size={15} />
						{copied ? 'Copied' : 'Copy'}
					</button>
				</div>
				{#if dialog.result.webhook === 'failed'}
					<div class="callout amb">
						<span>
							Telegram could not be told about the new token, so the bot is not receiving saves yet.
							Rotate again to retry.
						</span>
					</div>
				{:else if dialog.result.webhook === 'skipped'}
					<div class="callout amb">
						<span>The bot token is not set on the Worker, so Telegram was not updated.</span>
					</div>
				{/if}
				<div class="foot"><button class="btn pri" onclick={close}>Done</button></div>
			{:else if dialog.kind === 'rotate'}
				<h2 class="h2" id="door-dialog">
					{dialog.door.state === 'active' ? 'Rotate' : 'Create'} the {dialog.door.label} token?
				</h2>
				<p class="note">
					{dialog.door.state === 'active'
						? 'The current token stops working at once. Anything using it fails until it has the new one.'
						: 'This turns the door on with a new token.'}
				</p>
				<div class="foot">
					<button class="btn" onclick={close} disabled={working}>Cancel</button>
					<button class="btn pri" onclick={confirm} disabled={working}>
						{working ? 'Working…' : dialog.door.state === 'active' ? 'Rotate' : 'Create'}
					</button>
				</div>
			{:else}
				<h2 class="h2" id="door-dialog">Revoke the {dialog.door.label} token?</h2>
				<p class="note">That door stops accepting saves until you create a new token.</p>
				<div class="foot">
					<button class="btn" onclick={close} disabled={working}>Cancel</button>
					<button class="btn danger" onclick={confirm} disabled={working}>
						{working ? 'Working…' : 'Revoke'}
					</button>
				</div>
			{/if}
		</div>
	</div>
{/if}
