import type { components } from '#lib/api/types.js';
import { m } from '#lib/paraglide/messages.js';
import { serverOptionText, serverText } from '#lib/server-text.svelte.ts';

type SettingDefinition = components['schemas']['SettingDefinition'];
type MessageFunction = () => string;

function asGeneratedMessageRegistry<Module extends object>(module: Module) {
	// SAFETY: Paraglide generates callable exports. Destination setting message keys identify the
	// zero-input publishing-setting subset, but arrive as server metadata rather than static keys.
	return module as Module & Record<string, MessageFunction | undefined>;
}

const messageRegistry = asGeneratedMessageRegistry(m);

export function settingLabel(setting: SettingDefinition): string {
	const messageKey = setting.message_key.replaceAll('.', '_');
	return messageRegistry[messageKey]?.() ?? serverText(setting.label);
}

// The name shown for one fixed choice of a select setting.
export function settingOptionLabel(setting: SettingDefinition, option: string): string {
	const audience = setting.options_source ? undefined : audienceLabel(setting, option);
	if (audience) return audience;
	if (setting.key === 'mention_policy') {
		if (option === 'none') return m.compose_setting_mention_none();
		if (option === 'everyone') return m.compose_setting_mention_everyone();
		return m.compose_setting_mention_selected();
	}
	if (setting.key === 'graduation_strategy' && option === 'SS_PERFORMANCE') {
		return m.compose_setting_graduation_performance();
	}
	if (setting.key === 'license' && option === 'creativeCommon') {
		return m.compose_setting_license_creative_commons();
	}
	return serverOptionText(option);
}

// The name shown for a choice the provider returned for this account.
// Playlists, boards and channels keep the names their owners gave them;
// TikTok's audience choices are fixed values, named here in the reader's language.
export function providerOptionLabel(
	setting: SettingDefinition,
	option: { value: string; label: string }
): string {
	return audienceLabel(setting, option.value) ?? option.label;
}

// What a page that only shows a setting writes for its stored value. Null when
// that is just the provider's own ID, as for a category or a playlist: a bare
// number tells the reader nothing.
export function settingValueLabel(
	setting: SettingDefinition | undefined,
	value: string
): string | null {
	if (!setting) return value;
	if (setting.options_source) return audienceLabel(setting, value) ?? null;
	return setting.options?.includes(value) ? settingOptionLabel(setting, value) : value;
}

function audienceLabel(setting: SettingDefinition, option: string): string | undefined {
	if (setting.key !== 'privacy_level') return;
	switch (option) {
		case 'PUBLIC_TO_EVERYONE':
			return m.accounts_zernio_audience_everyone();
		case 'MUTUAL_FOLLOW_FRIENDS':
			return m.accounts_zernio_audience_friends();
		case 'FOLLOWER_OF_CREATOR':
			return m.analytics_summary_followers();
		case 'SELF_ONLY':
			return m.accounts_zernio_audience_self();
	}
}
