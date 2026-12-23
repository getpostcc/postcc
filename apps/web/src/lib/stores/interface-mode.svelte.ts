import { browser } from '$app/env';
import type { InterfaceMode } from '#lib/app-navigation.ts';
import { readLocalStorage, writeLocalStorage } from '#lib/safe-storage.ts';

const storageKey = 'postcc-interface-mode';

// Navigation starts with the few destinations publishing needs. People who want
// the editors, inbox, analytics and automations switch to every feature; the
// choice stays on this device, like the other sidebar preferences.
class InterfaceModeStore {
	mode = $state<InterfaceMode>(
		browser && readLocalStorage(storageKey) === 'full' ? 'full' : 'simple'
	);

	set(mode: InterfaceMode) {
		this.mode = mode;
		writeLocalStorage(storageKey, mode);
	}

	toggle() {
		this.set(this.mode === 'simple' ? 'full' : 'simple');
	}
}

export const interfaceMode = new InterfaceModeStore();
