import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import { supportContacts } from '../../apps/user/support';
import { appResources } from '../../apps/user/src/locales';
import Help from '../../apps/user/src/view/settings/help';

const auth = { session: { generation: 'first' }, launch: { mode: 'telegram' }, user: { idx: '01234567890123456' } };
vi.mock('../../apps/user/src/auth/context', () => ({ useAuth: () => auth }));
afterEach(() => {
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
  history.replaceState(null, '', '/');
  auth.launch.mode = 'telegram';
  auth.session.generation = 'first';
});

async function help(env: Record<string, string>) {
  const { email, telegram } = supportContacts(env);
  vi.stubEnv('APP_SUPPORT_EMAIL', email);
  vi.stubEnv('APP_SUPPORT_TELEGRAM', telegram);
  vi.stubGlobal('scrollTo', vi.fn());
  const i18n = await createAppI18n('user', appResources, 'en');
  const view = () => <MemoryRouter><I18nextProvider i18n={i18n}><Help/></I18nextProvider></MemoryRouter>;
  const { rerender } = render(view());
  return () => rerender(view());
}

it('rejects extra recipients, mail headers and non-username Telegram destinations at build time', () => {
  for (const value of ['a@example.test,b@example.test', 'a@example.test?body=hi', 'a@example.test%0abcc:b@example.test', 'a@invalid']) {
    expect(() => supportContacts({ DEXWALLET_APP_SUPPORT_EMAIL: value })).toThrow('SUPPORT_EMAIL');
  }
  for (const value of ['https://t.me/redirect', 'support?start=foo', 'support/1234', '@']) {
    expect(() => supportContacts({ DEXWALLET_APP_SUPPORT_TELEGRAM: value })).toThrow('SUPPORT_TELEGRAM');
  }
});

it('opens only the configured contact without putting the draft or account into the URL or bridge payload', async () => {
  const postEvent = vi.fn();
  vi.stubGlobal('TelegramWebviewProxy', { postEvent });
  history.replaceState(null, '', '/#tgWebAppVersion=8.0&tgWebAppPlatform=web&tgWebAppThemeParams={}');
  await help({ DEXWALLET_APP_SUPPORT_EMAIL: 'desk+app@example.test', DEXWALLET_APP_SUPPORT_TELEGRAM: '@demo_support' });
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'The transfer is pending' } });
  expect(screen.getByRole('link', { name: /desk\+app/ })).toHaveAttribute('href', 'mailto:desk+app@example.test');
  const link = screen.getByRole('link', { name: /@demo_support/ });
  expect(link).toHaveAttribute('href', 'https://t.me/demo_support');
  expect(postEvent).not.toHaveBeenCalled();
  fireEvent.click(link);
  expect(postEvent.mock.calls).toEqual([['web_app_open_tg_link', JSON.stringify({ path_full: '/demo_support' })]]);
});

it('keeps single-channel App builds usable when automatic copying fails and drops drafts on account changes', async () => {
  auth.launch.mode = 'browser';
  vi.stubEnv('NATIVE_APP', 'true');
  const rerender = await help({ DEXWALLET_APP_SUPPORT_EMAIL: 'desk@example.test' });
  expect(screen.queryByRole('link', { name: /Telegram/ })).not.toBeInTheDocument();
  expect(screen.getByText('On-chain')).toHaveAttribute('href', '/records?view=chain');
  const writeText = vi.fn().mockRejectedValueOnce(new Error('Clipboard access denied'));
  vi.stubGlobal('navigator', { clipboard: { writeText } });
  fireEvent.click(screen.getByRole('button', { name: 'Copy email' }));
  expect(await screen.findByRole('status')).toHaveTextContent('manually');
  expect(writeText).toHaveBeenCalledWith('desk@example.test');
  expect(screen.getByText('desk@example.test')).toBeVisible();
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'Question for support' } });
  auth.session.generation = 'second';
  rerender();
  expect(screen.getByRole('textbox')).toHaveValue('');
});
