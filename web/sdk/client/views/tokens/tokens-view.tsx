'use client';

import { useEffect, useMemo, useState } from 'react';
import {
  Button,
  Callout,
  DataTable,
  Dialog,
  EmptyState,
  Flex,
  Headline,
  Image,
  Skeleton,
  Text,
  Tooltip
} from '@raystack/apsara';
import type { DataTableQuery, DataTableSort } from '@raystack/apsara';
import { FilterIcon } from '@raystack/apsara/icons';
import { PlusIcon, ExclamationTriangleIcon } from '@radix-ui/react-icons';
import { useInfiniteQuery } from '@connectrpc/connect-query';
import { FrontierServiceQueries } from '@raystack/proton/frontier';
import { useDebouncedValue } from '~hooks';
import { useFrontier } from '~/client/contexts/FrontierContext';
import { useBillingPermission } from '~/client/hooks/useBillingPermission';
import { useTokens } from '~/client/hooks/useTokens';
import { AuthTooltipMessage, getFormattedNumberString } from '~/client/utils';
import { DEFAULT_DATE_FORMAT } from '~/client/utils/constants';
import {
  DEFAULT_PAGE_SIZE,
  getConnectNextPageParam
} from '~/client/utils/connect-pagination';
import { transformDataTableQueryToRQLRequest } from '~/client/utils/transform-query';
import { ViewContainer } from '~/client/components/view-container';
import { ViewHeader } from '~/client/components/view-header';
import coin from '~/client/assets/coin.svg';
import { InfoFilledIcon } from '~/client/assets/icons/InfoFilledIcon';
import { getColumns } from './components/columns';
import { AddTokensDialog } from './components/add-tokens-dialog';
import styles from './tokens-view.module.css';

const addTokensDialogHandle = Dialog.createHandle();

const DEFAULT_SORT: DataTableSort = { name: 'createdAt', order: 'desc' };

const INITIAL_QUERY: DataTableQuery = {
  offset: 0,
  limit: DEFAULT_PAGE_SIZE
};

const TRANSFORM_OPTIONS = {
  fieldNameMapping: {
    createdAt: 'created_at',
    userTitle: 'user_title'
  }
};

const NoTokens = () => (
  <EmptyState
    icon={<ExclamationTriangleIcon />}
    heading="No Transactions"
  />
);

const ErrorState = () => (
  <EmptyState
    icon={<ExclamationTriangleIcon />}
    heading="Error loading transactions"
    subHeading="Something went wrong. Please try refreshing the page."
  />
);

export function TokensView() {
  const {
    config,
    activeOrganization,
    billingDetails,
    isActiveOrganizationLoading,
    isBillingAccountLoading
  } = useFrontier();

  const { isAllowed, isFetching: isPermissionsFetching } =
    useBillingPermission();
  const { tokenBalance, isTokensLoading, isTokensError } = useTokens();

  const organizationId = activeOrganization?.id ?? '';

  const [tableQuery, setTableQuery] = useState<DataTableQuery>(INITIAL_QUERY);

  const computedQuery = useMemo(
    () => transformDataTableQueryToRQLRequest(tableQuery, TRANSFORM_OPTIONS),
    [tableQuery]
  );

  const query = useDebouncedValue(computedQuery, 200);

  const {
    data: infiniteData,
    isLoading: isTransactionsListLoading,
    isFetchingNextPage,
    fetchNextPage,
    hasNextPage,
    isError,
    error: transactionsError
  } = useInfiniteQuery(
    FrontierServiceQueries.searchOrganizationTokens,
    { id: organizationId, query },
    {
      enabled: !!organizationId,
      pageParamKey: 'query',
      getNextPageParam: lastPage =>
        getConnectNextPageParam(lastPage, { query }, 'organizationTokens'),
      staleTime: 0,
      refetchOnWindowFocus: false,
      retry: 1,
      retryDelay: 1000
    }
  );

  useEffect(() => {
    if (transactionsError) {
      console.error('Unable to fetch transactions', transactionsError);
    }
  }, [transactionsError]);

  const transactionsData = useMemo(
    () =>
      infiniteData?.pages?.flatMap(page => page.organizationTokens) ?? [],
    [infiniteData]
  );

  const isBillingAccountPending =
    !activeOrganization?.id ||
    isActiveOrganizationLoading ||
    isBillingAccountLoading;

  const isLoading =
    isBillingAccountPending || isTokensLoading || isPermissionsFetching;

  const isTxnDataLoading =
    (isLoading || isTransactionsListLoading || isFetchingNextPage) && !isError;

  const onTableQueryChange = (newQuery: DataTableQuery) => {
    setTableQuery(newQuery);
  };

  const fetchMore = async () => {
    if (hasNextPage && !isFetchingNextPage && !isError) {
      try {
        await fetchNextPage();
      } catch (err) {
        console.error('Unable to fetch next page of transactions', err);
      }
    }
  };

  const columns = useMemo(
    () =>
      getColumns({
        dateFormat: config.dateFormat || DEFAULT_DATE_FORMAT
      }),
    [config.dateFormat]
  );

  const creditMin = billingDetails?.creditMin ?? BigInt(0);
  const isPostpaid = creditMin < BigInt(0);
  const creditLimit = -creditMin;
  const availableTokens = tokenBalance - creditMin;
  const usedTokens = tokenBalance < BigInt(0) ? -tokenBalance : BigInt(0);
  const usedPercent = isPostpaid
    ? Number((usedTokens * BigInt(100)) / creditLimit)
    : 0;
  const isCreditLimitReached = isPostpaid && availableTokens <= BigInt(0);
  const usageMessage = isCreditLimitReached
    ? 'You’ve reached your credit limit. To continue using the platform, please clear your pending invoice or add more tokens.'
    : usedPercent > 0
    ? `You’ve consumed ${usedPercent}% of your credit limit.`
    : null;

  const formatNumber = (value: bigint) =>
    getFormattedNumberString(value, config?.locale);

  const billingSupportEmail = config.billing?.supportEmail;
  const description = billingSupportEmail
    ? `Oversee your billing and invoices. For more details, contact ${billingSupportEmail}`
    : 'Oversee your billing and invoices.';

  const disableAddTokensBtn = isLoading || !isAllowed;

  return (
    <ViewContainer>
      <ViewHeader title="Tokens" description={description} />

      {!isLoading && !isTokensError && usageMessage ? (
        <Callout
          type="accent"
          highContrast
          icon={<InfoFilledIcon />}
          className={styles.callout}
        >
          {usageMessage}
        </Callout>
      ) : null}

      <Flex className={styles.balancePanel} direction="column" gap={5}>
        <Flex
          className={isPostpaid ? styles.balanceHeader : undefined}
          justify="between"
          align="start"
        >
          <Flex gap={4} align="center">
            <Image
              src={coin as unknown as string}
              alt="coin"
              className={styles.coinIcon}
            />
            <Flex direction="column" gap={2}>
              <Text size="mini" weight="medium" variant="secondary">
                {isPostpaid ? 'Available Tokens' : 'Available tokens'}
              </Text>
              {isLoading ? (
                <Skeleton height="var(--rs-line-height-t2)" width="120px" />
              ) : (
                <Headline size="t2" weight="medium">
                  {isTokensError ? '-' : formatNumber(availableTokens)}
                </Headline>
              )}
            </Flex>
          </Flex>
          {isLoading ? (
            <Skeleton height="28px" width="100px" />
          ) : (
            <Tooltip>
              <Tooltip.Trigger disabled={isAllowed} render={<span />}>
                <Button
                  variant="outline"
                  color="neutral"
                  size="small"
                  leadingIcon={<PlusIcon />}
                  onClick={() => addTokensDialogHandle.open(null)}
                  disabled={disableAddTokensBtn}
                  data-test-id="frontier-sdk-add-tokens-btn"
                >
                  Add tokens
                </Button>
              </Tooltip.Trigger>
              {!isAllowed && (
                <Tooltip.Content>{AuthTooltipMessage}</Tooltip.Content>
              )}
            </Tooltip>
          )}
        </Flex>
        {isPostpaid ? (
          <Flex gap={7}>
            <Flex gap={3} align="center">
              <Text size="micro" variant="tertiary">
                Credit limit
              </Text>
              <Text size="micro">{formatNumber(creditLimit)}</Text>
            </Flex>
            <Flex gap={3} align="center">
              <Text size="micro" variant="tertiary">
                Used Credit
              </Text>
              {isLoading ? (
                <Skeleton height="var(--rs-line-height-micro)" width="48px" />
              ) : (
                <Text size="micro">
                  {isTokensError ? '-' : formatNumber(usedTokens)}
                </Text>
              )}
            </Flex>
          </Flex>
        ) : null}
      </Flex>

      {/* wait for the card's final height, so it does not push the table down */}
      {isBillingAccountPending ? null : (
        <DataTable
          columns={columns}
          data={transactionsData}
          isLoading={isTxnDataLoading}
          defaultSort={DEFAULT_SORT}
          mode="server"
          onTableQueryChange={onTableQueryChange}
          onLoadMore={fetchMore}
          query={tableQuery}
        >
          <Flex direction="column" gap={5} style={{ width: '100%' }}>
            <Text size="small" weight="medium">
              Token transactions
            </Text>
            <DataTable.Filters
              className={styles.filtersBar}
              trigger={
                <Button
                  variant="outline"
                  color="neutral"
                  size="small"
                  leadingIcon={<FilterIcon />}
                >
                  Filter
                </Button>
              }
            />
            <DataTable.VirtualizedContent
              classNames={{ root: styles.tableRoot }}
              rowHeight={48}
              overscan={10}
              emptyState={isError ? <ErrorState /> : <NoTokens />}
            />
          </Flex>
        </DataTable>
      )}

      <AddTokensDialog handle={addTokensDialogHandle} />
    </ViewContainer>
  );
}
