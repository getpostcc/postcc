import { afterEach, expect, it } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { instanceSettingCopy, instanceSettingOptionLabel } from './instance-setting-copy.ts';
import { loadServerText } from './server-text.svelte.ts';

const registrations = {
	key: 'OPENPOST_DISABLE_REGISTRATIONS',
	label: 'Disable new registrations',
	description:
		'Stop new password and identity-provider registrations once the first account exists. Invitations and existing users are not affected.'
};

afterEach(async () => {
	setLocale('en', { reload: false });
	await loadServerText();
});

it('shows instance configuration in the reader language', async () => {
	expect(instanceSettingCopy(registrations)).toEqual({
		label: registrations.label,
		description: registrations.description
	});

	setLocale('zh', { reload: false });
	await loadServerText();
	expect(instanceSettingCopy(registrations).label).toBe('关闭新用户注册');
	expect(instanceSettingOptionLabel('OPENPOST_EMAIL_PROVIDER', '', 'Not configured')).toBe(
		'未配置'
	);

	// Portuguese keeps its own copy, written per setting.
	setLocale('pt', { reload: false });
	await loadServerText();
	expect(instanceSettingCopy(registrations).label).toBe('Desativar novos registos');
});
