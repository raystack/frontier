'use client';

import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Amount,
  Button,
  Flex,
  Skeleton,
  Tabs,
  Text
} from '@raystack/apsara';
import { useFrontier } from '~/client/contexts/FrontierContext';
import { usePlans } from '../hooks/use-plans';
import { hasTrial } from '../helpers';
import { PlanChangeAction, getPlanChangeAction } from '~/client/utils';
import { isSlotDefault } from '~/client/utils/slot';
import {
  DEFAULT_DATE_SHORT_FORMAT,
  SUBSCRIPTION_STATES
} from '~/client/utils/constants';
import { timestampToDayjs } from '~/utils/timestamp';
import {
  IntervalKeys,
  IntervalLabelMap,
  IntervalPricingWithPlan,
  PlanIntervalPricing
} from '~/src/types';
import type { Plan } from '@raystack/proton/frontier';
import type { PlanActionKind, Slot } from '~/shared/types';
import styles from './plan-card.module.css';

export interface PlanCardProps {
  plan: PlanIntervalPricing;
  currentPlan?: IntervalPricingWithPlan;
  selectedInterval: IntervalKeys;
  onIntervalChange: (interval: IntervalKeys) => void;
  allowAction: boolean;
  onConfirmPlanChange?: (payload: { planId: string; amount?: number; currency?: string }) => void;
  planCard?: Slot<{
    kind: PlanActionKind;
    plan: Plan;
    allowAction: boolean;
    intervals: IntervalKeys[];
    selectedInterval: IntervalKeys;
    onIntervalChange: (interval: IntervalKeys) => void;
    onChangePlan: () => void;
  }>;
}

export function PlanCard({
  plan,
  currentPlan,
  selectedInterval,
  onIntervalChange,
  allowAction,
  onConfirmPlanChange,
  planCard
}: PlanCardProps) {
  const { config } = useFrontier();

  const plans = useMemo(
    () => Object.values(plan.intervals),
    [plan.intervals]
  );

  const {
    checkBasePlan,
    checkoutPlan,
    checkAlreadyTrialed,
    hasAlreadyTrialed,
    isTrialCheckLoading,
    isCurrentlyTrialing,
    subscriptions
  } = usePlans();

  const planIntervals = useMemo(
    () =>
      plans
        .sort((a, b) => a.weightage - b.weightage)
        .map(i => i.interval),
    [plans]
  );

  const selectedIntervalPricing = plan.intervals[selectedInterval];

  const showPerMonthPrice =
    config?.billing?.showPerMonthPrice === true && selectedInterval === 'year';

  const perIntervalLabel = showPerMonthPrice
    ? 'per seat/month'
    : `per seat/${selectedInterval}`;

  const amount = showPerMonthPrice
    ? (selectedIntervalPricing?.amount || 0) / 12
    : selectedIntervalPricing?.amount;

  const action: PlanChangeAction = useMemo(() => {
    const isCurrentPlanSelectedPlan =
      selectedIntervalPricing?.planId === currentPlan?.planId;
    const isCurrentPlanBasePlan =
      checkBasePlan(selectedIntervalPricing?.planId) &&
      currentPlan?.planId === undefined;

    if (isCurrentPlanSelectedPlan || isCurrentPlanBasePlan) {
      return {
        kind: 'current',
        disabled: true,
        btnLabel: 'Current',
        btnLoadingLabel: 'Current',
        btnVariant: 'outline',
        btnColor: 'neutral',
        btnSize: 'small',
        btnDoneLabel: ''
      };
    }

    return {
      disabled: false,
      ...getPlanChangeAction(
        selectedIntervalPricing?.weightage,
        currentPlan?.weightage
      )
    };
  }, [
    checkBasePlan,
    currentPlan?.planId,
    currentPlan?.weightage,
    selectedIntervalPricing?.planId,
    selectedIntervalPricing?.weightage
  ]);

  const onPlanActionClick = useCallback(() => {
    if (action.kind === 'current') return;
    onConfirmPlanChange?.({
      planId: selectedIntervalPricing?.planId,
      amount: selectedIntervalPricing?.amount,
      currency: selectedIntervalPricing?.currency
    });
  }, [action.kind, onConfirmPlanChange, selectedIntervalPricing]);

  const isFree = !selectedIntervalPricing?.amount;

  // Trial logic
  const isUpgrade = action.kind === 'upgrade';
  const planHasTrial = useMemo(() => hasTrial(plans), [plans]);
  const planIds = useMemo(() => plans.map(p => p.planId), [plans]);

  useEffect(() => {
    if (planHasTrial) {
      checkAlreadyTrialed(planIds);
    }
  }, [checkAlreadyTrialed, planHasTrial, planIds]);

  const trialSubscription = subscriptions.find(
    sub =>
      planIds.includes(sub.planId || '') &&
      sub.state === SUBSCRIPTION_STATES.TRIALING
  );

  const shortDateFormat = config?.shortDateFormat || DEFAULT_DATE_SHORT_FORMAT;
  const trialEndDate = trialSubscription?.trialEndsAt
    ? timestampToDayjs(trialSubscription?.trialEndsAt)?.format(shortDateFormat)
    : '';

  const showTrialButton =
    isUpgrade && !hasAlreadyTrialed && planHasTrial && !isCurrentlyTrialing;

  const [isTrialCheckoutLoading, setIsTrialCheckoutLoading] = useState(false);

  const checkoutTrial = useCallback(() => {
    setIsTrialCheckoutLoading(true);
    checkoutPlan({
      planId: selectedIntervalPricing?.planId,
      isTrial: true,
      onSuccess: data => {
        setIsTrialCheckoutLoading(false);
        window.location.href = data?.checkoutUrl as string;
      }
    });
  }, [checkoutPlan, selectedIntervalPricing?.planId]);

  const customCard = planCard?.({
    kind: action.kind,
    plan: selectedIntervalPricing?.plan,
    allowAction,
    intervals: planIntervals,
    selectedInterval,
    onIntervalChange,
    onChangePlan: onPlanActionClick
  });
  if (!isSlotDefault(customCard)) {
    return (
      <Flex direction="column" className={styles.customCard}>
        {customCard}
      </Flex>
    );
  }

  return (
    <Flex direction="column" gap={6} className={styles.card}>
      <Flex direction="column" gap={3}>
        <Text size="small" weight="medium">
          {plan.title}
        </Text>
        <Flex gap={1} align="end">
          {isFree ? (
            <span className={styles.priceLabel}>Free</span>
          ) : (
            <>
              <Text className={styles.priceLabel}>
                <Amount
                  value={amount || 0}
                  currency={selectedIntervalPricing?.currency}
                  hideDecimals={config?.billing?.hideDecimals}
                />
              </Text>
              <Text size="small" variant="secondary">
                {perIntervalLabel}
              </Text>
            </>
          )}
        </Flex>
      </Flex>

      <Flex direction="column" gap={5} align="end">
        {allowAction ? (
          <Button
            variant={action.btnVariant}
            color={action.btnColor}
            size={action.btnSize}
            className={styles.actionBtn}
            onClick={onPlanActionClick}
            disabled={action?.disabled}
            data-test-id={`frontier-sdk-plan-action-button-${plan?.slug}`}
          >
            {action.btnLabel}
          </Button>
        ) : null}
        {planIntervals.length > 1 ? (
          <Tabs
            value={selectedInterval}
            onValueChange={value => onIntervalChange(value as IntervalKeys)}
            className={styles.intervalTabs}
          >
            <Tabs.List className={styles.intervalTabsList}>
              {planIntervals.map(key => (
                <Tabs.Tab
                  value={key}
                  key={key}
                  className={styles.intervalTab}
                  data-test-id={`frontier-sdk-plan-interval-toggle-${plan.slug}-${key}`}
                >
                  {IntervalLabelMap[key]}
                </Tabs.Tab>
              ))}
            </Tabs.List>
          </Tabs>
        ) : null}
        {allowAction ? (
          <Flex justify="center" align="center" className={styles.trialWrapper}>
            {isTrialCheckLoading ? (
              <Skeleton height="32px" width="100%" />
            ) : trialEndDate ? (
              <Text size="small" variant="secondary">
                Trial ends on: {trialEndDate}
              </Text>
            ) : showTrialButton ? (
              <Button
                variant="outline"
                color="neutral"
                size="small"
                onClick={checkoutTrial}
                disabled={action?.disabled || isTrialCheckoutLoading}
                loading={isTrialCheckoutLoading}
                loaderText="Loading..."
                data-test-id={`frontier-sdk-plan-trial-link-${plan?.slug}`}
              >
                Start a free trial
              </Button>
            ) : null}
          </Flex>
        ) : null}
      </Flex>
    </Flex>
  );
}
