import { getPlanChangeAction } from './index';

describe('getPlanChangeAction', () => {
  it('returns upgrade when the next plan weighs more', () => {
    expect(getPlanChangeAction(110, 100).kind).toBe('upgrade');
  });

  it('returns upgrade when there is no current plan', () => {
    expect(getPlanChangeAction(110, undefined).kind).toBe('upgrade');
  });

  it('returns downgrade when the next plan weighs less', () => {
    expect(getPlanChangeAction(0, 110).kind).toBe('downgrade');
  });

  it('returns change when both plans weigh the same', () => {
    expect(getPlanChangeAction(110, 110).kind).toBe('change');
  });
});
