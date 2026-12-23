<script lang="ts">
	import * as Select from '@openpost/ui/components/select';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		getTimezoneLabel,
		timezoneOptions,
		type TimezoneOption
	} from '#lib/settings/settings-data.ts';

	let {
		id,
		value = $bindable('UTC'),
		disabled = false,
		triggerClass = 'w-full',
		noneLabel,
		onchange
	}: {
		id: string;
		value?: string;
		disabled?: boolean;
		triggerClass?: string;
		/** When given, the list starts with this choice for no time zone (an empty value). */
		noneLabel?: string;
		onchange?: (value: string) => void;
	} = $props();

	const groupedTimezones = $derived.by(() => {
		const groups: Record<string, TimezoneOption[]> = {};
		for (const option of timezoneOptions(value, getLocaleTag())) {
			(groups[option.group] ??= []).push(option);
		}
		return groups;
	});

	function regionLabel(group: string): string {
		switch (group) {
			case 'Africa':
				return m.timezone_region_africa();
			case 'America':
				return m.timezone_region_america();
			case 'Antarctica':
				return m.timezone_region_antarctica();
			case 'Arctic':
				return m.timezone_region_arctic();
			case 'Asia':
				return m.timezone_region_asia();
			case 'Atlantic':
				return m.timezone_region_atlantic();
			case 'Australia':
				return m.timezone_region_australia();
			case 'Etc':
				return m.timezone_region_etc();
			case 'Europe':
				return m.timezone_region_europe();
			case 'Indian':
				return m.timezone_region_indian();
			case 'Pacific':
				return m.timezone_region_pacific();
			default:
				return group;
		}
	}
</script>

<Select.Root
	type="single"
	{value}
	{disabled}
	onValueChange={(next) => {
		value = next;
		onchange?.(next);
	}}
>
	<Select.Trigger {id} class={triggerClass}>
		{!value && noneLabel ? noneLabel : getTimezoneLabel(value, getLocaleTag())}
	</Select.Trigger>
	<Select.Content class="max-h-80 overflow-y-auto">
		{#if noneLabel}
			<Select.Item value="">{noneLabel}</Select.Item>
		{/if}
		{#each Object.entries(groupedTimezones) as [group, values] (group)}
			<Select.Group>
				<Select.GroupHeading class="text-xs">{regionLabel(group)}</Select.GroupHeading>
				{#each values as option (option.value)}
					<Select.Item value={option.value}>{option.label}</Select.Item>
				{/each}
			</Select.Group>
		{/each}
	</Select.Content>
</Select.Root>
