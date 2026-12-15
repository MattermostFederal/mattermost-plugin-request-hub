import {expect, test} from '@playwright/test';

import {
    DEFAULT_COMPLIANCE_SECTIONS,
    parseComplianceSections,
    serializeComplianceSections,
    slugSectionID,
    utf8ByteLength,
    validateComplianceDrafts,
} from './ComplianceSectionsEditor';

test.describe('ComplianceSectionsEditor helpers', () => {
    test('parse empty returns []', () => {
        expect(parseComplianceSections('')).toEqual([]);
        expect(parseComplianceSections('not-json')).toEqual([]);
    });

    test('round-trips title and text', () => {
        const raw = serializeComplianceSections([
            {id: 'a', title: ' Alpha ', text: ' Body ', required: true},
            {id: '', title: 'Beta', text: 'Two', required: false},
        ]);
        expect(raw).not.toBeNull();
        const parsed = parseComplianceSections(raw!);
        expect(parsed).toEqual([
            {id: 'a', title: 'Alpha', text: 'Body', required: true},
            {id: 'beta', title: 'Beta', text: 'Two', required: true},
        ]);
    });

    test('rejects incomplete rows', () => {
        expect(serializeComplianceSections([
            {id: 'a', title: 'Only title', text: '', required: true},
        ])).toBeNull();
    });

    test('built-in pack has stable ids', () => {
        expect(DEFAULT_COMPLIANCE_SECTIONS.map((s) => s.id)).toEqual([
            'authorized_use',
            'responsibility',
            'credentials',
            'least_privilege',
            'audit_and_review',
            'accuracy',
        ]);
    });

    test('slugSectionID', () => {
        expect(slugSectionID('Authorized use only', 0)).toBe('authorized_use_only');
        expect(slugSectionID('!!!', 2)).toBe('section_3');
    });

    test('utf8ByteLength matches Go string length for non-ASCII', () => {
        expect(utf8ByteLength('abc')).toBe(3);
        expect(utf8ByteLength('Ж')).toBe(2);
        expect(utf8ByteLength('Ж'.repeat(61))).toBe(122);
    });

    test('validateComplianceDrafts rejects titles over 120 UTF-8 bytes', () => {
        const title = 'Ж'.repeat(61); // 122 bytes, 61 JS code units
        expect(title.length).toBe(61);
        expect(validateComplianceDrafts([
            {id: 'a', title, text: 'Body', required: true},
        ])).toMatch(/too long/);
        expect(serializeComplianceSections([
            {id: 'a', title, text: 'Body', required: true},
        ])).toBeNull();
    });
});
