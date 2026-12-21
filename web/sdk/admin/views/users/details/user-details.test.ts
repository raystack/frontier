import { jest } from '@jest/globals';
import * as React from 'react';

const setSubmitState = jest.fn();
let stateIndex = 0;
const UserProvider = () => null;

jest.unstable_mockModule('react', () => ({
  ...React,
  useCallback: (callback: unknown) => callback,
  useState: () => {
    const states = [
      [false, jest.fn()],
      ['', jest.fn()],
      [undefined, setSubmitState]
    ];
    return states[stateIndex++];
  }
}));
jest.unstable_mockModule('@raystack/apsara', () => ({
  Flex: () => null,
  EmptyState: () => null,
  Spinner: () => null
}));
jest.unstable_mockModule('../../../components/PageTitle', () => ({
  PageTitle: () => null
}));
jest.unstable_mockModule('../../../assets/icons/UsersIcon', () => ({
  default: () => null
}));
jest.unstable_mockModule('./layout', () => ({ UserDetailsLayout: () => null }));
jest.unstable_mockModule('./user-context', () => ({ UserProvider }));
jest.unstable_mockModule('@connectrpc/connect-query', () => ({
  useQuery: () => ({
    data: { user: { id: 'user' } },
    isLoading: false,
    refetch: jest.fn()
  })
}));
jest.unstable_mockModule('@raystack/proton/frontier', () => ({
  FrontierServiceQueries: { getUser: {} }
}));
jest.unstable_mockModule('../../../hooks/useTerminology', () => ({
  useTerminology: () => ({})
}));
jest.unstable_mockModule('./tabs', () => ({ useDefaultUserTabs: () => [] }));

describe('user details search registration', () => {
  it('stores and unregisters callbacks without invoking them as state updaters', async () => {
    const { UserDetailsView } = await import('./user-details');
    stateIndex = 0;
    const element = UserDetailsView({ userId: 'user' });
    expect(element.type).toBe(UserProvider);
    const { setOnSubmit } = element.props.value.search;
    const handler = jest.fn();

    setOnSubmit(handler);
    expect(handler).not.toHaveBeenCalled();
    const register = setSubmitState.mock.calls[0][0] as () => unknown;
    expect(register()).toBe(handler);

    setOnSubmit(undefined);
    const unregister = setSubmitState.mock.calls[1][0] as () => unknown;
    expect(unregister()).toBeUndefined();
  });
});
