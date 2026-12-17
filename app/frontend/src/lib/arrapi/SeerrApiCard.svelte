<script lang="ts">
	import { t } from '#lib/core/i18n/i18n.svelte.ts';
	import SettingsCard from '#lib/ui/SettingsCard.svelte';
	import { to } from '#lib/core/paths.ts';

	let { on, busy, save }: { on: boolean; busy: boolean; save: (el: HTMLInputElement) => void } = $props();
	const address = $derived(typeof location === 'undefined' ? '' : location.origin + to('/seerr'));
</script>

<SettingsCard id="seerr-api-card" title={t('arrapi.seerrApi.title')} description={t('arrapi.seerrApi.description')} icon="requests">
	<div class="srow">
		<div class="txt">
			<label for="seerr-api-on">{t('arrapi.seerrApi.switch')}</label>
			{#if on}<span class="hint">{t('arrapi.seerrApi.address')} <code class="mono" data-testid="seerr-api-address">{address}</code></span>{/if}
		</div>
		<div class="ctl">
			<label class="switch">
				<input id="seerr-api-on" type="checkbox" checked={on} disabled={busy} aria-busy={busy} onchange={(e) => save(e.currentTarget)} data-testid="seerr-api-on" />
				<span class="sw" aria-hidden="true"></span>
			</label>
		</div>
	</div>
</SettingsCard>
