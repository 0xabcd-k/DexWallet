import { useEffect, useState } from 'react';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import type { WithdrawalChannelData } from '@dexwallet/api-contract/platform';
import { AccountKind, getBalances } from '../../api/balances';
import { cents } from '../../api/transfers';
import { formatCents } from '../../api/reward-transfers';
import { Failure } from '../../auth/context';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords, type WalletRecord } from '../../app/native/local-wallet/repository';

export function useManagedWallet(userIdx: string, enabled: boolean) {
  const [state, setState] = useState<{ wallet?: WalletRecord | undefined; error?: unknown }>();
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    let active = true;
    setState(undefined);
    void listWalletRecords(userIdx, nativeCatalog, nativeVault).then(records => {
      // Match the default in U04. Never substitute a connected external wallet.
      if (active) setState({ wallet: records.find(r => r.available && r.state === 'ready') });
    }, error => { if (active) setState({ error }); });
    return () => { active = false; };
  }, [userIdx, enabled, revision]);
  return { ...state, loading: !state, retry: () => setRevision(n => n + 1) };
}

export function useWithdrawalFunds(channel: WithdrawalChannelData | undefined, revision: number) {
  const [refresh, setRefresh] = useState(0);
  const [state, setState] = useState<{ available?: bigint; error?: unknown }>({});
  useEffect(() => {
    if (!channel) return;
    const controller = new AbortController();
    setState({});
    void getBalances(controller.signal).then(accounts => {
      if (controller.signal.aborted) return;
      const balance = accounts.find(a => a.kind === AccountKind.usd)?.balance;
      const available = balance && cents(balance);
      if (typeof available !== 'bigint') throw new TypeError('Missing available USD balance');
      setState({ available });
    }).catch(error => { if (!controller.signal.aborted) setState({ error }); });
    return () => controller.abort();
  }, [channel, revision, refresh]);
  const min = channel?.minUsd ? cents(channel.minUsd) : undefined;
  const max = channel?.maxUsd ? cents(channel.maxUsd) : undefined;
  const { available } = state;
  const maximum = available !== undefined && max !== undefined ? (available < max ? available : max) : undefined;
  function problem(value: string) {
    const amount = cents(value);
    if (!amount || min === undefined || max === undefined) return 'wdInvalidAmount';
    if (amount < min || amount > max) return 'wdOutOfRange';
    if (available === undefined) return 'wdBalanceMissing';
    return amount > available ? 'transferInsufficient' : undefined;
  }
  return { ...state, maximum: maximum !== undefined && maximum > 0n && min !== undefined && maximum >= min ? formatCents(maximum) : undefined,
    problem, retry: () => setRefresh(n => n + 1) };
}

export function AvailableUSD({ funds, busy }: { funds: ReturnType<typeof useWithdrawalFunds>; busy: boolean }) {
  const { t } = useTranslation();
  return <>
    <div className="wd-available">
      <span>{t('availableBalance')}</span>
      <b>{funds.available !== undefined ? formatAmount(formatCents(funds.available), 'USD') : funds.error ? '—' : t('common:loading')}</b>
      <button type="button" onClick={funds.retry} disabled={busy}>{t(funds.error ? 'common:retry' : 'refreshBalances')}</button>
    </div>
    {funds.error !== undefined && <Failure error={funds.error}/>}
  </>;
}
