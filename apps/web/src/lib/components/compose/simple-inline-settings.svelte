<!--
	Optional settings that a platform's posting rules want on the publish page
	itself, shown in the simple layout under the account's required fields.

	TikTok's Content Sharing Guidelines ask for the interaction choices and the
	commercial content disclosure on the posting page, off until the author
	turns them on and greyed out when the account has them disabled:
	https://developers.tiktok.com/doc/content-sharing-guidelines

	The YouTube API Services Terms of Service (9.1) ask that users can mark a
	video as made for kids before they upload it:
	https://developers.google.com/youtube/terms/api-services-terms-of-service#notices-to-users

	The settings, their rules and their texts come from the resolved capability,
	exactly as in the settings dialog. This only chooses which of them the simple
	page shows without opening that dialog.
-->
<script lang="ts">
	import type { SocialAccount } from '#lib/api/client.ts';
	import type { components } from '#lib/api/types.js';
	import { Checkbox } from '@openpost/ui/components/checkbox';
	import AppSelect from '#lib/components/app-select.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import SettingNoticeText from '#lib/components/setting-notice-text.svelte';
	import type { ComposerSettings } from '#lib/components/compose/modes.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { serverText } from '#lib/server-text.svelte.ts';
	import { settingLabel } from '#lib/setting-label.ts';
	import { getPlatformKey } from '#lib/utils.ts';
	import {
		conditionsMet,
		parentToggleAllows,
		requiresAnyOfMessage,
		requiresAnyOfUnmet,
		settingDisabledReason,
		settingIsDisabled,
		toggleChanges,
		toggleIsOn,
		visibleNotices,
		type SettingNotice
	} from './setting-rules';

	type SettingDefinition = components['schemas']['SettingDefinition'];

	const tiktokKeys = [
		'comment',
		'duet',
		'stitch',
		'commercial_content',
		'brand_organic_toggle',
		'brand_content_toggle'
	];
	const youtubeKeys = ['self_declared_made_for_kids'];

	function inlineKeys(platform: string): readonly string[] {
		switch (getPlatformKey(platform)) {
			case 'tiktok':
				return tiktokKeys;
			case 'youtube':
				return youtubeKeys;
			default:
				return [];
		}
	}

	interface Props {
		account: SocialAccount;
		/** Every setting the account's current format offers. */
		settings: SettingDefinition[];
		values: ComposerSettings;
		notices: SettingNotice[] | null | undefined;
		/** `null` leaves a yes-or-no choice unanswered. */
		onChange: (key: string, value: boolean | null) => void;
	}

	let { account, settings, values, notices, onChange }: Props = $props();

	const keys = $derived(inlineKeys(account.platform));
	// In the order the platform's own posting page uses, whatever the catalogue's order.
	const shown = $derived(
		settings
			.filter(
				(setting) =>
					keys.includes(setting.key) &&
					setting.type === 'boolean' &&
					!setting.legacy &&
					conditionsMet(setting.dependencies, values) &&
					parentToggleAllows(settings, values, setting)
			)
			.toSorted((a, b) => keys.indexOf(a.key) - keys.indexOf(b.key))
	);
	// A yes-or-no choice that may stay unanswered is a select, not a checkbox.
	const choices = $derived(shown.filter((setting) => setting.control === 'optional_boolean'));
	const toggles = $derived(shown.filter((setting) => setting.control !== 'optional_boolean'));
	// A toggle with nested options gets its own block; the others share a row.
	const families = $derived(
		toggles
			.filter((setting) => !setting.parent && settings.some((it) => it.parent === setting.key))
			.map((parent) => {
				const children = toggles.filter((setting) => setting.parent === parent.key);
				const family = [parent.key, ...children.map((child) => child.key)];
				return {
					parent,
					children,
					notices: visibleNotices(notices, 'setting', values).filter(
						(notice) => notice.after && family.includes(notice.after)
					)
				};
			})
	);
	const row = $derived(
		toggles.filter(
			(setting) => !setting.parent && !families.some((family) => family.parent.key === setting.key)
		)
	);
	// Toggles in the row share one line per reason.
	const rowReasons = $derived([...new Set(row.map(offReason).filter(Boolean))]);

	function isOn(setting: SettingDefinition): boolean {
		return toggleIsOn(settings, values, setting.key);
	}

	/** Why the toggle cannot be turned on, or '' when it can. */
	function offReason(setting: SettingDefinition): string {
		if (setting.unavailable_reason) return serverText(setting.unavailable_reason);
		if (!settingIsDisabled(setting, values)) return '';
		return settingDisabledReason(setting, values) || m.compose_setting_blocked();
	}

	function rowReasonId(reason: string): string | undefined {
		const index = rowReasons.indexOf(reason);
		return index < 0 ? undefined : `simple-setting-${account.id}-row-reason-${index}`;
	}

	function change(setting: SettingDefinition, checked: boolean) {
		for (const [key, value] of toggleChanges(settings, setting, checked)) onChange(key, value);
	}

	function answer(setting: SettingDefinition): string {
		const value = values[setting.key];
		return value === true ? 'true' : value === false ? 'false' : 'unanswered';
	}
</script>

{#snippet toggle(setting: SettingDefinition, inRow = false)}
	{@const reason = offReason(setting)}
	{@const on = isOn(setting)}
	{@const id = `simple-setting-${account.id}-${setting.key}`}
	<div>
		<!-- A choice saved earlier stays visible and can still be turned off. -->
		<label
			class={[
				'flex min-h-11 items-center gap-3 text-sm md:min-h-9',
				reason && !on && 'text-muted-foreground'
			]}
			title={reason || undefined}
		>
			<Checkbox
				{id}
				class="size-5"
				checked={on}
				disabled={Boolean(reason) && !on}
				aria-describedby={reason ? (inRow ? rowReasonId(reason) : `${id}-reason`) : undefined}
				onCheckedChange={(checked) => change(setting, checked)}
			/>
			<span>{settingLabel(setting)}</span>
		</label>
		<!-- The row prints each of its reasons once, under the row. -->
		{#if !inRow && reason}
			<p id="{id}-reason" class="ms-8 text-xs text-muted-foreground">{reason}</p>
		{:else if !inRow && setting.help}
			<p class="ms-8 text-xs text-muted-foreground">{serverText(setting.help)}</p>
		{/if}
	</div>
{/snippet}

{#if shown.length > 0}
	<div class="space-y-2" data-testid="simple-inline-settings-{account.id}">
		{#each choices as setting (setting.key)}
			{@const id = `simple-setting-${account.id}-${setting.key}`}
			{@const unavailable = serverText(setting.unavailable_reason ?? '')}
			<div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
				<div class="min-w-0 sm:flex-1">
					<label class="text-sm font-medium" for={id}>{settingLabel(setting)}</label>
					{#if unavailable || setting.help}
						<p id="{id}-reason" class="text-xs text-muted-foreground">
							{unavailable || serverText(setting.help ?? '')}
						</p>
					{/if}
				</div>
				<AppSelect
					{id}
					ariaLabel={settingLabel(setting)}
					ariaDescribedBy={unavailable || setting.help ? `${id}-reason` : undefined}
					class="h-11 w-full sm:w-auto sm:min-w-52 sm:shrink-0"
					value={answer(setting)}
					disabled={Boolean(unavailable)}
					options={[
						{ value: 'unanswered', label: m.common_not_specified() },
						{ value: 'true', label: m.common_yes() },
						{ value: 'false', label: m.common_no() }
					]}
					onValueChange={(value) =>
						onChange(setting.key, value === 'unanswered' ? null : value === 'true')}
				/>
			</div>
		{/each}
		{#if row.length > 0}
			<div>
				<div class="flex flex-wrap gap-x-6">
					{#each row as setting (setting.key)}
						{@render toggle(setting, true)}
					{/each}
				</div>
				{#each rowReasons as reason (reason)}
					<p id={rowReasonId(reason)} class="text-xs text-muted-foreground">{reason}</p>
				{/each}
			</div>
		{/if}
		{#each families as family (family.parent.key)}
			<div class="space-y-1">
				{@render toggle(family.parent)}
				{#if family.children.length > 0}
					<div class="ms-8 space-y-1">
						{#each family.children as child (child.key)}
							{@render toggle(child)}
						{/each}
					</div>
				{/if}
				{#if requiresAnyOfUnmet(family.parent, values)}
					<InlineNotice tone="error" size="compact" message={requiresAnyOfMessage(family.parent)} />
				{/if}
				{#each family.notices as notice (notice.key)}
					<InlineNotice tone="info" size="compact">
						<p><SettingNoticeText {notice} /></p>
					</InlineNotice>
				{/each}
			</div>
		{/each}
	</div>
{/if}
