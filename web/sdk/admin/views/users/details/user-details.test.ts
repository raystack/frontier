import { jest } from '@jest/globals';
import * as React from 'react';

const setVisibility = jest.fn();
const setQuery = jest.fn();
let stateIndex = 0;
const UserProvider = () => null;
const submitRef: { current: ((query: string) => void) | undefined } = {
  current: undefined
};

jest.unstable_mockModule('react', () => ({
  ...React,
  useCallback: (callback: unknown) => callback,
  useRef: () => submitRef,
  useState: () => {
    const states = [
      [false, setVisibility],
      ['', setQuery]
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
  it('registers, replaces and unregisters inline callbacks without scheduling a render', async () => {
    const { UserDetailsView } = await import('./user-details');
    stateIndex = 0;
    const element = UserDetailsView({ userId: 'user' });
    expect(element.type).toBe(UserProvider);
    const { setOnSubmit, onSubmit } = element.props.value.search;
    const handler = jest.fn();

    onSubmit('before');
    setOnSubmit((query: string) => handler(query));
    expect(handler).not.toHaveBeenCalled();
    onSubmit('first');
    expect(handler).toHaveBeenCalledWith('first');

    const replacement = jest.fn();
    setOnSubmit(undefined);
    setOnSubmit((query: string) => replacement(query));
    onSubmit('second');
    expect(handler).toHaveBeenCalledTimes(1);
    expect(replacement).toHaveBeenCalledWith('second');

    setOnSubmit(undefined);
    onSubmit('after');
    expect(replacement).toHaveBeenCalledTimes(1);
    expect(setVisibility).not.toHaveBeenCalled();
    expect(setQuery).not.toHaveBeenCalled();
    expect(stateIndex).toBe(2);
  });
});
