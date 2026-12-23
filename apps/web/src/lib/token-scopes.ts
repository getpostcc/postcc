import { m } from '#lib/paraglide/messages.js';

/** The name people see for an access scope, here and on the authorization page. */
export function tokenScopeLabel(value: string): string {
	if (value === 'api:read') return m.settings_token_scope_api_read();
	if (value === 'api:write') return m.settings_token_scope_api_write();
	if (value === 'mcp:read') return m.settings_token_scope_mcp_read();
	if (value === 'mcp:full') return m.settings_token_scope_mcp();
	if (value === 'cli:full') return m.settings_token_scope_cli();
	return value;
}
