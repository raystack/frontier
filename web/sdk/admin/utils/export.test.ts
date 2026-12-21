import { create } from '@bufbuild/protobuf';
import {
  RQLExportRequestSchema,
  RQLFilterSchema,
  RQLSortSchema
} from '@raystack/proton/frontier';
import { isFilteredExport, toExportFileName } from './export';

const filter = create(RQLFilterSchema, {
  name: 'state',
  operator: 'eq',
  value: { case: 'stringValue', value: 'paid' }
});
const sort = create(RQLSortSchema, { name: 'created_at', order: 'desc' });

describe('isFilteredExport', () => {
  it.each([
    ['no filters and no search', {}, false],
    ['a sort alone', { sort: [sort] }, false],
    ['a filter', { filters: [filter] }, true],
    ['a search', { search: 'acme' }, true]
  ])('%s', (_, init, want) => {
    expect(isFilteredExport(create(RQLExportRequestSchema, init))).toBe(want);
  });
});

describe('toExportFileName', () => {
  it('keeps the name of an unfiltered export', () => {
    const query = create(RQLExportRequestSchema, { sort: [sort] });
    expect(toExportFileName('invoices.csv', query)).toBe('invoices.csv');
  });

  it('adds -filtered before the extension of a filtered export', () => {
    const query = create(RQLExportRequestSchema, { search: 'acme' });
    expect(toExportFileName('invoices.csv', query)).toBe(
      'invoices-filtered.csv'
    );
  });

  it('adds -filtered to a name without an extension', () => {
    const query = create(RQLExportRequestSchema, { filters: [filter] });
    expect(toExportFileName('invoices', query)).toBe('invoices-filtered');
  });
});
