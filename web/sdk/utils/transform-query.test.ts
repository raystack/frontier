import { transformDataTableQueryToRQLRequest } from './transform-query';

describe('transformDataTableQueryToRQLRequest', () => {
  it('drops a multiselect filter with no values', () => {
    const rql = transformDataTableQueryToRQLRequest({
      filters: [
        { name: 'actor_type', operator: 'in', value: [], stringValue: '' }
      ]
    });

    expect(rql.filters).toEqual([]);
  });

  it('keeps a multiselect filter with values', () => {
    const rql = transformDataTableQueryToRQLRequest({
      filters: [
        {
          name: 'state',
          operator: 'in',
          value: ['paid', 'open'],
          stringValue: 'paid,open'
        }
      ]
    });

    expect(rql.filters).toHaveLength(1);
    expect(rql.filters[0]).toMatchObject({
      name: 'state',
      operator: 'in',
      value: { case: 'stringValue', value: 'paid,open' }
    });
  });
});
