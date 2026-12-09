import { create } from '@bufbuild/protobuf';
import { FeatureSchema, PlanSchema } from '@raystack/proton/frontier';
import { getFeatureRows, groupPlansPricingByInterval, hasTrial } from './index';

describe('hasTrial', () => {
  const teamPlans = (monthlyTrialDays: bigint) => [
    create(PlanSchema, {
      id: 'plan-monthly',
      title: 'Team',
      interval: 'month',
      trialDays: monthlyTrialDays,
      metadata: { plan_group_id: 'team' }
    }),
    create(PlanSchema, {
      id: 'plan-yearly',
      title: 'Team',
      interval: 'year',
      metadata: { plan_group_id: 'team' }
    })
  ];

  it('is false when no interval of the plan has trial days', () => {
    const [team] = groupPlansPricingByInterval(teamPlans(BigInt(0)));

    expect(hasTrial(Object.values(team.intervals))).toBe(false);
  });

  it('is true when one interval of the plan has trial days', () => {
    const [team] = groupPlansPricingByInterval(teamPlans(BigInt(30)));

    expect(hasTrial(Object.values(team.intervals))).toBe(true);
  });
});

describe('getFeatureRows', () => {
  const feature = (name: string, title: string, weightage?: number) =>
    create(FeatureSchema, {
      name,
      title,
      metadata: weightage === undefined ? {} : { weightage }
    });

  it('leaves out a feature with no title', () => {
    const rows = getFeatureRows([
      feature('workflows', 'Workflows', 2),
      feature('retired_feature', ''),
      feature('audit_logs', 'Audit Logs', 1)
    ]);

    expect(rows.map(row => row.name)).toEqual(['audit_logs', 'workflows']);
  });

  it('orders rows by weightage', () => {
    const rows = getFeatureRows([
      feature('audit_logs', 'Audit Logs', 3),
      feature('sso', 'Single Sign-On', 1),
      feature('workflows', 'Workflows', 2)
    ]);

    expect(rows.map(row => row.name)).toEqual([
      'sso',
      'workflows',
      'audit_logs'
    ]);
  });
});
