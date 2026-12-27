import { describe, expect, it } from 'vitest';
import { offeredTemplates, stepOffered, templates, type StepServices } from './catalog.ts';
import { stepLocations } from './operations.ts';

const all: StepServices = { writing: true, decisions: true, shortLinks: true, outreach: true };
const none: StepServices = { writing: false, decisions: false, shortLinks: false, outreach: false };

describe('what a server can carry out', () => {
	it('offers every step and template where everything is set up', () => {
		for (const kind of ['ai_text', 'ai_decision', 'create_tracked_link', 'wait'] as const) {
			expect(stepOffered(kind, all), kind).toBe(true);
		}
		expect(offeredTemplates(all).map((template) => template.id)).toEqual(
			templates().map((template) => template.id)
		);
	});

	it('leaves out each step whose service is missing, and nothing else', () => {
		expect(stepOffered('ai_text', { ...all, writing: false })).toBe(false);
		expect(stepOffered('build_draft', { ...all, writing: false })).toBe(false);
		expect(stepOffered('ai_decision', { ...all, writing: false })).toBe(true);
		expect(stepOffered('ai_decision', { ...all, decisions: false })).toBe(false);
		expect(stepOffered('ai_router', { ...all, decisions: false })).toBe(false);
		expect(stepOffered('create_tracked_link', { ...all, shortLinks: false })).toBe(false);
		expect(stepOffered('link_report', { ...all, shortLinks: false })).toBe(false);
		expect(stepOffered('private_comment_reply', { ...all, outreach: false })).toBe(false);
		expect(stepOffered('wait', none)).toBe(true);
	});

	it('keeps only the templates that run without the missing services', () => {
		const offered = offeredTemplates(none);
		expect(offered.length).toBeGreaterThan(0);
		expect(offered.length).toBeLessThan(templates().length);
		for (const template of offered) {
			for (const { step } of stepLocations(template.definition.steps)) {
				expect(stepOffered(step.kind, none), `${template.id}: ${step.kind}`).toBe(true);
			}
		}
	});

	it('lets no reply go out unseen where outreach is off', () => {
		const deliveries = (outreach: boolean) =>
			offeredTemplates({ ...all, outreach })
				.flatMap((template) => [...stepLocations(template.definition.steps)])
				.map(({ step }) => step.inputs?.delivery?.literal);
		expect(deliveries(true)).toContain('automatic');
		expect(deliveries(false)).toContain('review');
		expect(deliveries(false)).not.toContain('automatic');
	});
});
