import { describe, expect, it } from 'vitest';
import {
	billingPeriodFromSearchParams,
	normalizeBillingPeriod,
	normalizeHostedPlanID,
	paddleTransactionIDFromSearchParams
} from './billing';
import { purchaseChoiceErrorCode } from './purchase-choice';

describe('hosted billing catalog', () => {
	it('rejects unknown plans instead of selecting Solo', () => {
		expect(normalizeHostedPlanID('AGENCY')).toBe('agency');
		expect(normalizeHostedPlanID('enterprise')).toBe('');
		expect(normalizeHostedPlanID('starter')).toBe('');
		expect(normalizeHostedPlanID('pro')).toBe('');
	});

	it('accepts only canonical monthly and annual billing periods', () => {
		expect(normalizeBillingPeriod('annual')).toBe('annual');
		expect(billingPeriodFromSearchParams(new URLSearchParams('billing_period=annual'))).toBe(
			'annual'
		);
		expect(normalizeBillingPeriod('yearly')).toBe('');
		expect(normalizeBillingPeriod('quarterly')).toBe('');
		expect(billingPeriodFromSearchParams(new URLSearchParams())).toBe('');
	});

	it('accepts only Paddle transaction IDs from managed payment links', () => {
		expect(
			paddleTransactionIDFromSearchParams(
				new URLSearchParams('_ptxn=txn_01jmanagedcheckout123456789')
			)
		).toBe('txn_01jmanagedcheckout123456789');
		expect(
			paddleTransactionIDFromSearchParams(new URLSearchParams('_ptxn=not-a-transaction'))
		).toBe('');
		expect(paddleTransactionIDFromSearchParams(new URLSearchParams())).toBe('');
	});
});

describe('purchase choice API errors', () => {
	it('uses the stable problem type instead of localized detail text', () => {
		expect(
			purchaseChoiceErrorCode({
				type: 'urn:openpost:problem:purchase-choice:expired',
				detail: 'La selección ya no está disponible.'
			})
		).toBe('expired');
		expect(
			purchaseChoiceErrorCode({
				type: 'urn:openpost:problem:purchase-choice:mismatch',
				detail: 'Copy can change without changing behavior.'
			})
		).toBe('mismatch');
	});

	it('fails closed for unknown or absent problem types', () => {
		expect(purchaseChoiceErrorCode({ detail: 'purchase choice has expired' })).toBe('unavailable');
		expect(
			purchaseChoiceErrorCode({
				type: 'urn:openpost:problem:purchase-choice:new-case',
				detail: 'A future case'
			})
		).toBe('unavailable');
	});
});
