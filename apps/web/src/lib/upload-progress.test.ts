import { expect, it } from 'vitest';
import type { VideoPreparationStage } from '#lib/video/types.ts';
import { overallProgress } from './upload-progress';

function run(video: boolean, steps: Array<[VideoPreparationStage, number]>) {
	const shown: number[] = [];
	const report = overallProgress(video, ({ fraction }) => shown.push(fraction));
	for (const [stage, fraction] of steps) report({ stage, fraction, message: '' });
	return shown;
}

it('counts a video once from preparing to checked, and never backwards', () => {
	const shown = run(true, [
		['inspecting', 0],
		['compressing', 0.5],
		['compressing', 1],
		// A second, smaller attempt starts its own count again.
		['compressing', 0.2],
		['uploading', 0],
		['uploading', 0.5],
		['uploading', 1],
		['finalizing', 0],
		['processing', 0],
		['processing', 1]
	]);
	expect(shown).toEqual([...shown].sort((a, b) => a - b));
	expect(shown[4]).toBe(0.5);
	expect(shown[6]).toBeCloseTo(0.85);
	expect(shown.at(-1)).toBe(1);
});

it('gives the whole count to sending when there is nothing else to do', () => {
	expect(
		run(false, [
			['uploading', 0.25],
			['uploading', 1],
			['finalizing', 0]
		])
	).toEqual([0.25, 1, 1]);
});
