import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { ApiError } from '@dexwallet/api-client';
import type { SolSurplusAccess, SolSurplusItem, SolSurplusListData } from '@dexwallet/api-contract/platform';
import { Failure, RequireAuth, useAuth } from '../../auth/context';
import { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
import { approveRefund, displaySOL, listRefunds, proveWallet, quoteRefund } from '../../app/native/chain-transfer/sol-surplus';
import '../chain-assets/style.less';
import './style.less';

export default function SolSurplus() {
  const { session } = useAuth();
  const userIdx = session.credential?.idx ?? '';
  return <RequireAuth><WalletPicker key={userIdx} userIdx={userIdx}/></RequireAuth>;
}

export function WalletPicker({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const { wallets, loading, error, refresh } = useViewingWallets(userIdx);
  const [id, setId] = useState('');
  const options = wallets.flatMap(w => {
    const address = w.accounts.find(a => a.network === 'solana')?.address;
    return w.source === 'local' && address ? [{ id: w.id, name: w.name, address }] : [];
  });
  const selected = options.find(w => w.id === id) ?? options[0];
  return <section className="chain-assets surplus">
    <p className="chain-testnet">{t('surplusIntro')}</p>
    {loading && <p role="status">{t('common:loading')}</p>}
    {error !== undefined && <><Failure error={error}/><Button onClick={refresh}>{t('common:retry')}</Button></>}
    {!loading && !selected && <><p>{t('surplusNoWallet')}</p><Link to="/local-wallets">{t('localWallets')}</Link></>}
    {selected && <>
      <label htmlFor="refund-wallet">{t('surplusWallet')}</label>
      <select id="refund-wallet" value={selected.id} onChange={e => setId(e.target.value)}>
        {options.map(w => <option key={w.id} value={w.id}>{w.name} · {w.address.slice(-6)}</option>)}
      </select>
      <p className="chain-address">{selected.address}</p>
      <Refunds key={selected.id + selected.address} userIdx={userIdx} id={selected.id} wallet={selected.address}/>
    </>}
  </section>;
}

function Refunds({ userIdx, id, wallet }: { userIdx: string; id: string; wallet: string }) {
  const { t } = useTranslation();
  const [proof, setProof] = useState<SolSurplusAccess>();
  const [page, setPage] = useState(1);
  const [result, setResult] = useState<SolSurplusListData>();
  const [quote, setQuote] = useState<SolSurplusItem>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [needsRefresh, setNeedsRefresh] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (!proof) return;
    const timer = window.setTimeout(() => setProof(undefined), Math.max(0, proof.readUntil * 1000 - Date.now()));
    return () => window.clearTimeout(timer);
  }, [proof]);

  async function run(action: (signal: AbortSignal) => Promise<void>) {
    if (active.current) return;
    const ctl = new AbortController();
    active.current = ctl;
    setBusy(true); setError(undefined);
    try { await action(ctl.signal); }
    catch (e) { if (!ctl.signal.aborted) setError(e); }
    finally { active.current = null; if (!ctl.signal.aborted) setBusy(false); }
  }
  function load(next: number) {
    void run(async signal => {
      const access = proof ?? await proveWallet(userIdx, id, wallet, signal);
      signal.throwIfAborted();
      const data = await listRefunds(access, next, signal);
      setResult(data); setPage(next); setProof(access); setQuote(undefined); setNeedsRefresh(false);
    });
  }
  function confirm(item: SolSurplusItem, terms: SolSurplusItem) {
    void run(async signal => {
      // A lost acknowledgement may hide an accepted signature. Read the case before signing again.
      setNeedsRefresh(true);
      const accepted = await approveRefund(userIdx, id, wallet, item, terms, signal);
      setResult(current => current && { ...current, items: current.items.map(r => r.eventIdx === item.eventIdx ? accepted : r) });
      setNeedsRefresh(false); setQuote(undefined);
    });
  }
  return <>
    {!proof && <p>{t('surplusReadOnly')}</p>}
    <Button color={proof ? 'default' : 'primary'} loading={busy} disabled={busy} onClick={() => load(page)}>
      {t(proof ? 'wdRefresh' : 'surplusRead')}
    </Button>
    {error instanceof ApiError && error.code === 'INSUFFICIENT_BALANCE'
      ? <p role="alert">{t('surplusTooSmall')}</p> : error !== undefined && <Failure error={error}/>}
    {needsRefresh && !busy && <p role="alert">{t('surplusCheckFirst')}</p>}
    {result?.items.length === 0 && <p role="status">{t('surplusEmpty')}</p>}
    {result?.items.map(item => {
      const terms = quote?.eventIdx === item.eventIdx ? quote : undefined;
      return <article key={item.eventIdx}>
        <h2>{t('surplus_' + item.state)}</h2>
        <dl>
          <dt>{t('surplusOriginal')}</dt><dd>{displaySOL(item.excessLamports)}</dd>
          <dt>{t('surplusCharged')}</dt><dd>{displaySOL(item.chargedLamports)}</dd>
          <dt>{t('surplusPending')}</dt><dd>{displaySOL(item.pendingLamports)}</dd>
          {item.sentLamports && <><dt>{t('surplusSent')}</dt><dd className="chain-quantity">{displaySOL(item.sentLamports)}</dd></>}
          {item.lastFeeLamports && <><dt>{t('surplusLastFee')}</dt><dd>{displaySOL(item.lastFeeLamports)}</dd></>}
        </dl>
        <details><summary>{t('surplusEvidence')}</summary><dl>
          <dt>{t('surplusIncoming')}</dt><dd>{item.incoming}/{item.instruction}</dd>
          <dt>{t('surplusCollector')}</dt><dd>{item.collector}</dd>
          {item.outgoing && <><dt>{t('surplusOutgoing')}</dt><dd>{item.outgoing}</dd></>}
        </dl></details>
        {item.responsibility && <p>{t('surplus_' + item.responsibility)}</p>}
        {item.state === 'ready' && !terms && <Button block disabled={!proof || busy || needsRefresh}
          onClick={() => proof && run(async signal => setQuote(await quoteRefund(proof, item, signal)))}>{t('surplusQuote')}</Button>}
        {item.state === 'authorized' && <Terms quote={item}/>}
        {terms && <Terms quote={terms} busy={busy || needsRefresh} cancel={() => setQuote(undefined)} confirm={() => confirm(item, terms)}/>}
      </article>;
    })}
    {result && (page > 1 || result.hasMore) && <div className="asset-actions">
      <Button disabled={busy || !proof || page === 1} onClick={() => load(page - 1)}>{t('surplusPrev')}</Button>
      <Button disabled={busy || !proof || !result.hasMore} onClick={() => load(page + 1)}>{t('pendingDepositNext')}</Button>
    </div>}
  </>;
}

function Terms({ quote, busy, cancel, confirm }: { quote: SolSurplusItem; busy?: boolean; cancel?: () => void; confirm?: () => void }) {
  const { t, i18n } = useTranslation();
  const until = quote.validUntil! * 1000;
  const [expired, setExpired] = useState(Date.now() >= until);
  useEffect(() => {
    const timer = window.setTimeout(() => setExpired(true), Math.max(0, until - Date.now()));
    return () => window.clearTimeout(timer);
  }, [until]);
  return <div className="surplus-terms">
    <dl>
      <dt>{t('surplusFee')}</dt><dd>{displaySOL(quote.feeLamports!)}</dd>
      <dt>{t('surplusCap')}</dt><dd>{displaySOL(quote.totalCapLamports!)}</dd>
      <dt>{t('surplusNet')}</dt><dd className="chain-quantity">{displaySOL(quote.netLamports!)}</dd>
      <dt>{t('surplusSponsor')}</dt><dd>{quote.sponsor}</dd>
      <dt>{t('surplusUntil')}</dt><dd>{new Date(until).toLocaleString(i18n.resolvedLanguage)}</dd>
    </dl>
    {expired && <p role="alert">{t('surplusExpired')}</p>}
    {confirm && <>
      <p>{t('surplusConsent')}</p>
      <Button block color="primary" disabled={busy || expired} onClick={confirm}>{t('surplusSign')}</Button>
      <Button block fill="none" disabled={busy} onClick={cancel}>{t('surplusCancel')}</Button>
    </>}
  </div>;
}
