import { jest } from '@jest/globals';
import { isValidElement, type ReactElement } from 'react';

const Search = () => null;
const onSubmit = jest.fn();
const search = {
  isVisible: true,
  query: 'saved query',
  onChange: jest.fn(),
  onSubmit: onSubmit as typeof onSubmit | undefined
};

jest.unstable_mockModule('@raystack/apsara', () => ({
  Avatar: () => null,
  Breadcrumb: Object.assign(() => null, {
    Item: () => null,
    Separator: () => null
  }),
  Chip: () => null,
  Flex: () => null,
  IconButton: () => null,
  Search,
  getAvatarColor: () => ''
}));
jest.unstable_mockModule('@raystack/apsara/icons', () => ({
  SidebarIcon: () => null
}));
jest.unstable_mockModule('../../../../assets/icons/UsersIcon', () => ({
  default: () => null
}));
jest.unstable_mockModule('../../../../components/navbar.module.css', () => ({
  default: {}
}));
jest.unstable_mockModule('../user-context', () => ({
  useUser: () => ({ user: { id: 'user' }, search, tabs: [] })
}));
jest.unstable_mockModule('../../../../hooks/useTerminology', () => ({
  useTerminology: () => ({ user: () => 'Users' })
}));
jest.unstable_mockModule('../../../../hooks/useAdminPaths', () => ({
  useAdminPaths: () => ({ users: 'users' })
}));
jest.unstable_mockModule('../tabs', () => ({
  getActiveTab: () => ({ key: '' })
}));

type SearchProps = {
  onChange: (event: { target: { value: string } }) => void;
  onKeyDown: (event: {
    key: string;
    keyCode: number;
    nativeEvent: { isComposing: boolean };
    currentTarget: { value: string };
  }) => void;
  onClear: () => void;
};

function findSearch(node: unknown): SearchProps | undefined {
  if (!isValidElement(node)) return undefined;
  const element = node as ReactElement<{ children?: unknown }>;
  if (element.type === Search) return element.props as SearchProps;
  const children = element.props.children;
  for (const child of Array.isArray(children) ? children : [children]) {
    const result = findSearch(child);
    if (result) return result;
  }
}

describe('user details navbar search', () => {
  let props: SearchProps;

  beforeAll(async () => {
    const { UserDetailsNavbar } = await import('./navbar');
    props = findSearch(UserDetailsNavbar({ toggleSidePanel: () => {} }))!;
  });

  beforeEach(() => {
    jest.clearAllMocks();
    search.onSubmit = onSubmit;
  });

  it('updates on change and submits the current input value only on Enter', () => {
    props.onChange({ target: { value: 'typed' } });
    expect(search.onChange).toHaveBeenCalledWith('typed');
    expect(search.onSubmit).not.toHaveBeenCalled();

    props.onKeyDown({
      key: 'Enter',
      keyCode: 13,
      nativeEvent: { isComposing: false },
      currentTarget: { value: 'typed' }
    });
    expect(search.onSubmit).toHaveBeenCalledWith('typed');
  });

  it('ignores other keys and IME composition Enter events', () => {
    for (const [key, keyCode, isComposing] of [
      ['Escape', 27, false],
      ['Enter', 13, true],
      ['Enter', 229, false]
    ] as const) {
      props.onKeyDown({
        key,
        keyCode,
        nativeEvent: { isComposing },
        currentTarget: { value: 'typed' }
      });
    }
    expect(search.onSubmit).not.toHaveBeenCalled();
  });

  it('clears the query and submits an empty string', () => {
    props.onClear();
    expect(search.onChange).toHaveBeenCalledWith('');
    expect(search.onSubmit).toHaveBeenCalledWith('');
  });

  it('keeps change and clear working without a submit handler', () => {
    search.onSubmit = undefined;
    props.onChange({ target: { value: 'typed' } });
    props.onKeyDown({
      key: 'Enter',
      keyCode: 13,
      nativeEvent: { isComposing: false },
      currentTarget: { value: 'typed' }
    });
    props.onClear();
    expect(search.onChange).toHaveBeenNthCalledWith(1, 'typed');
    expect(search.onChange).toHaveBeenNthCalledWith(2, '');
    expect(onSubmit).not.toHaveBeenCalled();
  });
});
