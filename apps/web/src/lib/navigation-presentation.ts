import type { ThemeIconRole } from '@openpost/ui/themes/index';
import type { NavigationGroupId, SidebarDestinationId } from '#lib/app-navigation.ts';
import { m } from '#lib/paraglide/messages.js';

/**
 * The name of a navigation destination. A page has one name in both interface
 * modes and on every screen size, so it keeps it when More features opens.
 */
export function navigationDestinationLabel(id: SidebarDestinationId): string {
	switch (id) {
		case 'new':
			return m.common_new_post();
		case 'publications':
			return m.nav_posts();
		case 'calendar':
			return m.common_calendar();
		case 'schedule':
			return m.settings_posting_schedule();
		case 'review':
			return m.nav_review();
		case 'communications':
			return m.common_inbox();
		case 'analytics':
			return m.common_analytics();
		case 'links':
			return m.compose_ai_context_links();
		case 'ideate':
			return m.common_ideas();
		case 'studio':
			return m.nav_studio();
		case 'media':
			return m.media_library_title();
		case 'collections':
			return m.collections_title();
		case 'members':
			return m.settings_members();
		case 'assistant':
			return m.settings_ai_assistant();
		case 'workflows':
			return m.nav_automations();
		case 'accounts':
			return m.common_accounts();
		case 'settings':
			return m.common_settings();
	}
}

export function navigationDestinationIcon(id: SidebarDestinationId): ThemeIconRole {
	switch (id) {
		case 'new':
			return 'compose';
		case 'publications':
			return 'publications';
		case 'calendar':
			return 'calendar';
		case 'schedule':
			return 'time';
		case 'review':
			return 'check';
		case 'communications':
			return 'communications';
		case 'analytics':
			return 'analytics';
		case 'links':
			return 'link';
		case 'ideate':
			return 'sparkles';
		case 'studio':
			return 'editors';
		case 'media':
			return 'media';
		case 'collections':
			return 'folder';
		case 'members':
			return 'users';
		case 'assistant':
			return 'assistant';
		case 'workflows':
			return 'repeat';
		case 'accounts':
			return 'organization';
		case 'settings':
			return 'settings';
	}
}

/** The name of a navigation group, shown once More features is open. */
export function navigationGroupLabel(id: NavigationGroupId): string {
	switch (id) {
		case 'publish':
			return m.theme_editor_publish();
		case 'create':
			return m.nav_group_create();
		case 'engage':
			return m.nav_group_engage();
		case 'data':
			return m.workflows_data();
		case 'team':
			return m.nav_group_collaborate();
		case 'ai':
			return m.workflows_ai_group();
	}
}
