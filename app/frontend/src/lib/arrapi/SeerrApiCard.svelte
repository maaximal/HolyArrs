<script lang="ts">
	import { t } from '#lib/core/i18n/i18n.svelte.ts';
	import SettingsCard from '#lib/ui/SettingsCard.svelte';
	import { onMount } from 'svelte';
	import { api } from '#lib/core/api.ts';
	import { plainMessage as message } from '#lib/core/settings.ts';
	import { toasts } from '#lib/core/toasts.svelte.ts';
	import { to } from '#lib/core/paths.ts';

	// The Seerr API: request apps made for Seerr search and ask through HolyArrs, each person with their own API key.
	let on = $state<boolean | null>(null);
	let busy = $state(false);
	const address = $derived(typeof location === 'undefined' ? '' : location.origin + to('/seerr'));

	onMount(async () => {
		try {
			on = (await api.get<{ seerr_api?: boolean }>('/settings/ui')).seerr_api === true;
		} catch {
			on = null;
		}
	});

	async function save(v: boolean, el: HTMLInputElement) {
		busy = true;
		try {
			on = (await api.put<{ seerr_api: boolean }>('/settings/ui', { seerr_api: v })).seerr_api;
			toasts.push(on ? t('arrapi.seerrApi.on') : t('arrapi.seerrApi.off'), 'ok');
		} catch (e) {
			el.checked = !v;
			toasts.push(t('arrapi.seerr.saveFail'), 'fail', { body: message(e) });
		} finally {
			busy = false;
		}
	}
</script>

<SettingsCard id="seerr-api-card" title={t('arrapi.seerrApi.title')} description={t('arrapi.seerrApi.description')} icon="requests">
	{#if on !== null}
		<div class="srow">
			<div class="txt">
				<label for="seerr-api-on">{t('arrapi.seerrApi.switch')}</label>
				{#if on}<span class="hint">{t('arrapi.seerrApi.address')} <code class="mono" data-testid="seerr-api-address">{address}</code></span>{/if}
			</div>
			<div class="ctl">
				<label class="switch">
					<input id="seerr-api-on" type="checkbox" checked={on} disabled={busy} aria-busy={busy} onchange={(e) => save(e.currentTarget.checked, e.currentTarget)} data-testid="seerr-api-on" />
					<span class="sw" aria-hidden="true"></span>
				</label>
			</div>
		</div>
	{/if}
</SettingsCard>
