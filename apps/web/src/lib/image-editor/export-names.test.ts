import { describe, expect, it } from 'vitest';
import {
	imageEditorArchiveFilename,
	imageEditorPageFilename,
	imageEditorPdfFilename
} from './export-names';
import { safeImageEditorProjectFilename } from './portable-project';

describe('downloaded design names', () => {
	it('uses the product name when the title has no letters a file name can keep', () => {
		expect(imageEditorPageFilename('海报', 'Page 1', 0, 'png')).toBe('postcc-design-page-01.png');
		expect(imageEditorArchiveFilename('海报')).toBe('postcc-design.zip');
		expect(imageEditorPdfFilename('海报')).toBe('postcc-design.pdf');
		expect(safeImageEditorProjectFilename('海报')).toBe('postcc-design.openpost-image');
	});
});
