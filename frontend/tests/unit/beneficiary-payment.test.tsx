import { MemoryRouter } from 'react-router';
import { fireEvent, render, screen } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { afterAll, beforeAll, expect, it, vi } from 'vitest';
import { appResources } from '../../apps/user/src/locales';
import * as client from '../../apps/user/src/api/account';
import * as wallets from '../../apps/user/src/app/native/chain-assets/use-wallets';
import * as catalog from '../../apps/user/src/app/native/chain-assets/api';

const recipient = '09876543210987654', receiveCode = 'https://app.test/#/pay?code=personal-fixture';
vi.mock('../../apps/user/src/auth/context', () => ({
  useAuth: () => ({ session: { generation: 1, credential: { issuer: 'test', idx: '01234567890123456' } }, launch: { mode: 'app' } }),
  Failure: () => <p role="alert">Request failed</p>,
}));
vi.mock('../../apps/user/src/auth/session', () => ({ session: { capture: () => ({}), matches: () => true } }));
vi.mock('../../apps/user/src/view/transfers/scanner', () => ({
  Scanner: ({ onScan }: { onScan: (s: string[]) => void }) => <button onClick={() => onScan([receiveCode])}>Scan fixture</button>,
}));
let Pay: typeof import('../../apps/user/src/view/transfers/pay').default;
beforeAll(async () => {
  vi.stubEnv('NATIVE_APP', 'true');
  await import('../../apps/user/src/view/chain-transfer/deposit');
  Pay = (await import('../../apps/user/src/view/transfers/pay')).default;
});
afterAll(() => vi.unstubAllEnvs());

it.each([['idx', 'SOL', 'solana-devnet'], ['scan', 'USDC', 'solana-devnet'], ['idx', 'USDT', 'solana-devnet'], ['scan', 'USDC', 'base-sepolia'], ['idx', 'ETH', 'base-sepolia'], ['scan', 'TRX', 'tron-nile'], ['idx', 'USDT', 'tron-nile'], ['scan', 'USDT', 'tron-nile'], ['idx', 'TON', 'ton-testnet'], ['scan', 'TON', 'ton-testnet'], ['idx', 'USDT', 'ton-testnet'], ['scan', 'USDT', 'ton-testnet']])('opens the %s payment flow and quotes %s on %s even with zero USD balance', async (mode, symbol, network) => {
  const mint = '2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5';
  const nileContract = 'TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn';
  const master = '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e';
  const ton = network === 'ton-testnet';
  const nile = network === 'tron-nile';
  const assetId = symbol === 'USDT' ? network + ':usdt:' + (ton ? master : nile ? nileContract : mint) : network + ':' + symbol.toLowerCase();
  const quantity = symbol === 'TON' ? '10' : symbol === 'TRX' ? '1' : symbol === 'SOL' ? '0.1' : symbol === 'ETH' ? '0.005' : symbol === 'USDC' ? '10' : '10.204081';
  const netUsd = symbol === 'ETH' ? '9.98' : nile ? '10.00' : '9.99';
  const target = mode === 'idx' ? { recipientIdx: recipient } : { receiveCode };
  vi.spyOn(catalog, 'getCatalog').mockResolvedValue([{ id: 'solana-devnet', family: 'solana', enabled: true, testnet: true,
    assets: [{ id: 'solana-devnet:sol', symbol: 'SOL', contract: '', decimals: 9, origin: 'native', depositPreview: true, beneficiaryDeposit: true },
      { id: 'solana-devnet:usdc', symbol: 'USDC', contract: '4zMMC9srt5Ri5X14GAgXhaHii3GnPAEERYPJgZJDncDU', decimals: 6, origin: 'issuer', beneficiaryDeposit: true },
      { id: 'solana-devnet:usdt:' + mint, symbol: 'USDT', contract: mint, decimals: 6, origin: 'test_fixture', beneficiaryDeposit: true },
      { id: 'solana-devnet:usdt:wrong', symbol: 'USDT', contract: mint, decimals: 6, origin: 'test_fixture', beneficiaryDeposit: true }] },
    { id: 'ton-testnet', family: 'ton', enabled: true, testnet: true, assets: [
      { id: 'ton-testnet:usdt:' + master, symbol: 'USDT', contract: master, decimals: 6, origin: 'test_fixture', beneficiaryDeposit: true },
      { id: 'ton-testnet:usdt:other', symbol: 'USDT', contract: master, decimals: 6, origin: 'test_fixture', beneficiaryDeposit: true },
      { id: 'ton-testnet:ton', symbol: 'TON', contract: '', decimals: 9, origin: 'native', beneficiaryDeposit: true },
    ] },
    { id: 'tron-nile', family: 'tron', enabled: true, testnet: true, assets: [
      { id: 'tron-nile:trx', symbol: 'TRX', contract: '', decimals: 6, origin: 'native', beneficiaryDeposit: true },
      { id: 'tron-nile:usdt:' + nileContract, symbol: 'USDT', contract: nileContract, decimals: 6, origin: 'test_fixture', beneficiaryDeposit: true },
      { id: 'tron-nile:usdt:wrong', symbol: 'USDT', contract: nileContract, decimals: 6, origin: 'test_fixture', beneficiaryDeposit: true },
    ] },
    { id: 'base-sepolia', family: 'base', enabled: true, testnet: true, assets: [
      { id: 'base-sepolia:eth', symbol: 'ETH', contract: '', decimals: 18, origin: 'native', beneficiaryDeposit: true },
      { id: 'base-sepolia:usdc', symbol: 'USDC', contract: '0x036CbD53842c5426634e7929541eC2318f3dCF7e', decimals: 6, origin: 'issuer', beneficiaryDeposit: true },
    ] }]);
  if (ton) {
    const accounts = [{ network: 'ton-testnet', address: '0:' + '1'.repeat(64) }];
    vi.spyOn(wallets, 'useViewingWallets').mockReturnValue({ wallets: [
      { id: 'v4', name: 'Old wallet', source: 'local', tonVersion: 'v4r2', accounts },
      { id: 'w5', name: 'W5 wallet', source: 'local', tonVersion: 'v5r1', accounts },
      { id: 'remote', name: 'External wallet', source: 'external', accounts },
    ], loading: false, error: undefined, connectionError: false, refresh: vi.fn() });
  }
  const lookups: unknown[] = [];
  const requests = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/resolve')) {
      lookups.push(options?.body);
      return decode({ data: { idx: recipient, nickname: 'Receiver B', avatarUrl: '' } });
    }
    if (path.endsWith('/accounts')) return decode({ data: { accounts: [
      ['usd_balance', 'USD', '0.00'], ['reward_usd', 'USD', '0.00'], ['task_points', 'POINT', '0'],
    ].map(([kind, unit, balance]) => ({ kind, unit, balance, heldBalance: balance, totalBalance: balance })) } });
    if (path.endsWith('/transfer-policy')) return decode({ data: { resetAt: new Date(Date.now() + 3600000).toISOString(),
      remainingToday: '0', plan: { minAmount: '0.01', maxAmount: '100', dailyOutgoingLimit: '100' } } });
    if (path.endsWith('/deposit-quotes/preview')) {
      const now = Date.now();
      return decode({ data: { assetId, gasAssetId: ton ? 'ton-testnet:ton' : network === 'tron-nile' ? 'tron-nile:trx' : network === 'base-sepolia' ? 'base-sepolia:eth' : 'solana-devnet:sol', beneficiaryIdx: recipient,
        grossUsd: '10.00', targetUsd: netUsd, netUsd, usdPerCoin: symbol === 'TON' ? '1' : symbol === 'TRX' ? '10' : symbol === 'SOL' ? '100' : symbol === 'ETH' ? '2000' : symbol === 'USDC' ? '1' : '0.98', payQuantity: quantity, estimatedGas: nile ? '0' : '0.00001', gasUsd: symbol === 'TON' ? '0.00001' : nile ? '0' : symbol === 'ETH' ? '0.02' : '0.001',
        asOf: now - 1000, quotedAt: now, expiresAt: now + 30000, rateVersion: 'test', walletFeePreview: true, canSubmit: false } });
    }
    throw new Error('Unexpected request ' + path);
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter initialEntries={[mode === 'idx' ? '/pay?manual=1' : '/pay']}><I18nextProvider i18n={i18n}><Pay/></I18nextProvider></MemoryRouter>);
  if (mode === 'idx') fireEvent.change(screen.getByLabelText('Recipient ID'), { target: { value: recipient } });
  else fireEvent.click(screen.getByText('Scan fixture'));
  await screen.findByText('Recipient: Receiver B');
  fireEvent.change(screen.getByLabelText('Transfer amount (USD)'), { target: { value: '10' } });
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
  expect(await screen.findByText('Receiver B')).toBeInTheDocument();
  expect(lookups).toEqual([target, { recipientIdx: recipient }]);
  expect(screen.getByRole('button', { name: 'Confirm payment' })).toBeDisabled();
  fireEvent.click(await screen.findByRole('button', { name: 'Pay from a blockchain wallet' }));
  expect(screen.getByText(recipient)).toBeInTheDocument();
  fireEvent.change(await screen.findByLabelText('Asset'), { target: { value: assetId } });
  if (symbol === 'USDT') {
    expect(screen.getAllByRole('option', { name: /USDT.*Test substitute token/ })).toHaveLength(3);
    expect(screen.getByText(ton ? 'Jetton master · ' + master : nile ? 'TRC-20 contract · ' + nileContract : 'Token mint · ' + mint)).toBeInTheDocument();
  }
  fireEvent.click(await screen.findByRole('button', { name: 'Get estimate' }));
  expect(await screen.findByText(quantity + ' ' + symbol)).toBeInTheDocument();
  expect(screen.getByLabelText('Deposit total (including gas)')).toHaveValue('10');
  expect(screen.getByText('Estimated credit to recipient').nextElementSibling).toHaveTextContent('$' + netUsd);
  expect(requests.mock.calls.at(-1)?.[2]?.body).toMatchObject({ beneficiaryIdx: recipient, assetId, grossUsd: '10' });
  if (ton) {
    fireEvent.click(await screen.findByRole('button', { name: i18n.t('chainChooseWallet') }));
    expect(await screen.findByRole('button', { name: /W5 wallet/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Old wallet|External wallet/ })).toBeNull();
  }
  expect(requests.mock.calls.some(([path]) => path.endsWith('/transfers'))).toBe(false);
});
