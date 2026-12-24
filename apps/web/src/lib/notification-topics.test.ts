import { expect, it } from 'vitest';
import {
	notificationTopicGroups,
	notificationTopicOffered,
	type NotificationTopicDefinition
} from './notification-topics';
import { m } from '#lib/paraglide/messages.js';

const topic = (id: string): NotificationTopicDefinition => ({
	id,
	group: 'account',
	presentation_key: id,
	critical_in_app: false,
	default_preference: { in_app: true, email_frequency: 'off' },
	email_frequencies: [],
	email_mutable: true,
	in_app_mutable: true,
	mute_applies: false,
	transactional: false
});

it('offers a notice about payments only where something can be paid', () => {
	expect(notificationTopicOffered('critical_billing', { mode: 'full', payments: false })).toBe(
		false
	);
	expect(notificationTopicOffered('critical_billing', { mode: 'simple', payments: true })).toBe(
		true
	);
	// The other topics do not depend on it.
	expect(notificationTopicOffered('publish_failed', { mode: 'simple', payments: false })).toBe(
		true
	);
	expect(notificationTopicOffered('workflow_approval', { mode: 'simple', payments: true })).toBe(
		false
	);
});

it('names billing in the group only while the group has it', () => {
	const label = (...ids: string[]) => notificationTopicGroups(ids.map(topic))[0].label;
	expect(label('security_action', 'critical_billing')).toBe(m.notifications_group_account());
	expect(label('security_action')).toBe(m.common_account());
});
