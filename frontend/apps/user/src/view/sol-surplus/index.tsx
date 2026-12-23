import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { ApiError } from '@dexwallet/api-client';
import type { BaseSurplusItem, SolSurplusAccess, SolSurplusItem } from '@dexwallet/api-contract/platform';
import { Failure, RequireAuth, useAuth } from '../../auth/context';
import { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
import { useChainCatalog } from '../chain-transfer/sources';
import { isMerchantTestUsdt, isSolanaBeneficiaryAsset, solanaDepositSOL, solanaDepositUSDC } from '../../api/solana-assets';
import { approveRefund, displayQuantity, displaySOL, needsFundingConsent, listRefunds, proveWallet, quoteRefund } from '../../app/native/chain-transfer/sol-surplus';
import { baseDepositETH, isBaseDepositETH } from '../../app/native/chain-transfer/base-deposit-asset';
import { approveBaseRefund, displayETH, listBaseRefunds, proveBaseWallet, quoteBaseRefund } from '../../app/native/chain-transfer/base-surplus';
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
  const [asset, setAsset] = useState(solanaDepositSOL);
  const catalog = useChainCatalog();
  const project = catalog.networks.find(n => n.enabled && n.testnet && n.id === 'solana-devnet' && n.family === 'solana')
    ?.assets.find(a => isSolanaBeneficiaryAsset(a) && isMerchantTestUsdt(a.id));
  const base = asset === baseDepositETH;
  const allowBase = catalog.networks.some(n => n.enabled && n.testnet && n.id === 'base-sepolia' && n.family === 'base' && n.assets.some(isBaseDepositETH));
  const options = wallets.flatMap(w => {
    const address = w.accounts.find(a => a.network === (base ? 'base' : 'solana'))?.address;
    return w.source === 'local' && address ? [{ id: w.id, name: w.name, address: base ? address.toLowerCase() : address }] : [];
  });
  const selected = options.find(w => w.id === id) ?? options[0];
  return <section className="chain-assets surplus">
    <label htmlFor="refund-asset">{t('surplusAsset')}</label>
    <select id="refund-asset" value={asset} onChange={e => setAsset(e.target.value)}>
      <option value={solanaDepositSOL}>SOL</option>
      <option value={solanaDepositUSDC}>USDC</option>
      {project && <option value={project.id}>{t('merchantTestUsdt')}</option>}
      {allowBase && <option value={baseDepositETH}>{t('chainNetwork_base-sepolia')} · ETH</option>}
    </select>
    {project && asset === project.id && <p className="chain-address">{t('surplusMint')} · {project.contract}</p>}
    {catalog.error !== undefined && <><Failure error={catalog.error}/><Button onClick={catalog.retry}>{t('common:retry')}</Button></>}
    <p className="chain-testnet">{t(base ? 'surplusBaseIntro' : 'surplusIntro')}</p>
    {loading && <p role="status">{t('common:loading')}</p>}
    {error !== undefined && <><Failure error={error}/><Button onClick={refresh}>{t('common:retry')}</Button></>}
    {!loading && !selected && <><p>{t(base ? 'surplusBaseNoWallet' : 'surplusNoWallet')}</p><Link to="/local-wallets">{t('localWallets')}</Link></>}
    {selected && <>
      <label htmlFor="refund-wallet">{t('surplusWallet')}</label>
      <select id="refund-wallet" value={selected.id} onChange={e => setId(e.target.value)}>
        {options.map(w => <option key={w.id} value={w.id}>{w.name} · {w.address.slice(-6)}</option>)}
      </select>
      <p className="chain-address">{selected.address}</p>
      <Refunds key={selected.id + selected.address + asset} asset={asset} userIdx={userIdx} id={selected.id} wallet={selected.address}/>
    </>}
  </section>;
}

type Item = SolSurplusItem | BaseSurplusItem;

function Refunds({ userIdx, id, wallet, asset }: { userIdx: string; id: string; wallet: string; asset: string }) {
  const { t } = useTranslation();
  const [proof, setProof] = useState<SolSurplusAccess>();
  const [page, setPage] = useState(1);
  const [result, setResult] = useState<{ items: Item[]; hasMore: boolean }>();
  const [quote, setQuote] = useState<Item>();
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
      const base = asset === baseDepositETH;
      const access = proof ?? await (base ? proveBaseWallet(userIdx, id, wallet, signal) : proveWallet(userIdx, id, wallet, asset, signal));
      signal.throwIfAborted();
      const data = await (base ? listBaseRefunds(access, next, signal) : listRefunds(access, next, signal));
      setResult(data); setPage(next); setProof(access); setQuote(undefined); setNeedsRefresh(false);
    });
  }
  function confirm(item: Item, terms: Item, acceptFunding: boolean) {
    void run(async signal => {
      // A lost acknowledgement may hide an accepted signature. Read the case before signing again.
      setNeedsRefresh(true);
      let accepted: Item;
      if ('excessWei' in terms && 'excessWei' in item) {
        accepted = await approveBaseRefund(userIdx, id, wallet, item, terms, signal);
      } else if ('excessAtoms' in terms && 'excessAtoms' in item) {
        accepted = await approveRefund(userIdx, id, wallet, item, terms, acceptFunding, signal);
      } else throw new TypeError('Refund network changed');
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
      const base = 'excessWei' in item;
      return <article key={item.eventIdx}>
        <h2>{t('surplus_' + item.state)}</h2>
        <dl>
          {base ? <>
            <dt>{t('surplusOriginal')}</dt><dd>{displayETH(item.excessWei)}</dd>
            <dt>{t('surplusCharged')}</dt><dd>{displayETH(item.chargedWei)}</dd>
            <dt>{t('surplusPending')}</dt><dd>{displayETH(item.pendingWei)}</dd>
            {item.sentWei && <><dt>{t('surplusSent')}</dt><dd className="chain-quantity">{displayETH(item.sentWei)}</dd></>}
            {item.lastFeeWei && <><dt>{t('surplusLastFee')}</dt><dd>{displayETH(item.lastFeeWei)}</dd></>}
          </> : <>
            <dt>{t('surplusOriginal')}</dt><dd>{displayQuantity(item.excessAtoms, item.assetId)}</dd>
            <dt>{t('surplusCharged')}</dt><dd>{displayQuantity(item.chargedAtoms, item.assetId)}</dd>
            <dt>{t('surplusPending')}</dt><dd>{displayQuantity(item.pendingAtoms, item.assetId)}</dd>
            {item.sentAtoms && <><dt>{t('surplusSent')}</dt><dd className="chain-quantity">{displayQuantity(item.sentAtoms, item.assetId)}</dd></>}
            {item.lastFundingLamports && item.lastFundingLamports !== '0' && <><dt>{t('surplusPaidFunding')}</dt><dd>{displaySOL(item.lastFundingLamports)}</dd></>}
            {item.lastFeeLamports && <><dt>{t('surplusLastFee')}</dt><dd>{displaySOL(item.lastFeeLamports)}</dd></>}
          </>}
        </dl>
        {base && item.state === 'residual' && <p>{t('surplusBaseRemainder')}</p>}
        <details><summary>{t('surplusEvidence')}</summary><dl>
          <dt>{t(base ? 'surplusBaseIncoming' : 'surplusIncoming')}</dt><dd>{item.incoming}{!base && '/' + item.instruction}</dd>
          <dt>{t('surplusCollector')}</dt><dd>{item.collector}</dd>
          {item.outgoing && <><dt>{t(base ? 'surplusBaseOutgoing' : 'surplusOutgoing')}</dt><dd>{item.outgoing}</dd></>}
        </dl></details>
        {item.responsibility && <p>{t('surplus_' + item.responsibility)}</p>}
        {item.state === 'ready' && !terms && <Button block disabled={!proof || busy || needsRefresh}
          onClick={() => proof && run(async signal => setQuote(await (base ? quoteBaseRefund(proof, item, signal) : quoteRefund(proof, item, signal))))}>{t('surplusQuote')}</Button>}
        {item.state === 'authorized' && <Terms quote={item}/>}
        {terms && <Terms key={terms.quoteIdx} quote={terms} busy={busy || needsRefresh} cancel={() => setQuote(undefined)} confirm={accept => confirm(item, terms, accept)}/>}
      </article>;
    })}
    {result && (page > 1 || result.hasMore) && <div className="asset-actions">
      <Button disabled={busy || !proof || page === 1} onClick={() => load(page - 1)}>{t('surplusPrev')}</Button>
      <Button disabled={busy || !proof || !result.hasMore} onClick={() => load(page + 1)}>{t('pendingDepositNext')}</Button>
    </div>}
  </>;
}

function Terms({ quote, busy, cancel, confirm }: { quote: Item; busy?: boolean; cancel?: () => void; confirm?: (acceptFunding: boolean) => void }) {
  const { t, i18n } = useTranslation();
  const [acceptFunding, setAcceptFunding] = useState(false);
  const base = 'excessWei' in quote;
  const needsFunding = !base && needsFundingConsent(quote);
  const symbol = !base && quote.assetId === solanaDepositUSDC ? 'USDC' : t('merchantTestUsdt');
  const until = quote.validUntil! * 1000;
  const [expired, setExpired] = useState(Date.now() >= until);
  useEffect(() => {
    const timer = window.setTimeout(() => setExpired(true), Math.max(0, until - Date.now()));
    return () => window.clearTimeout(timer);
  }, [until]);
  return <div className="surplus-terms">
    <dl>
      {base ? <>
        <dt>{t('surplusBaseBudget')}</dt><dd>{displayETH(quote.budgetWei!)}</dd>
        <dt>{t('surplusCap')}</dt><dd>{displayETH(quote.totalCapWei!)}</dd>
        <dt>{t('surplusNet')}</dt><dd className="chain-quantity">{displayETH(quote.netWei!)}</dd>
      </> : <>
        <dt>{t('surplusFee')}</dt><dd>{displaySOL(quote.feeLamports!)}</dd>
        {quote.assetId !== solanaDepositSOL && <>
          <dt>{t('surplusRates')}</dt><dd>SOL/USD {quote.solUsd} · {symbol}/USD {quote.tokenUsd ?? quote.usdcUsd}</dd>
          <dt>{t('surplusTokenFee')}</dt><dd>{displayQuantity(String(BigInt(quote.totalCapAtoms!) - BigInt(quote.chargedAtoms)), quote.assetId)}</dd>
          {quote.fundingLamports !== '0' && <>
            <dt>{t('surplusFunding', { symbol })}</dt><dd>{displaySOL(quote.fundingLamports!)}</dd>
            <dt>{t('surplusFundingCap')}</dt><dd>{displayQuantity(quote.fundingCapAtoms!, quote.assetId)}</dd>
          </>}
          <dt>{t('surplusMint')}</dt><dd>{quote.mint}</dd>
        </>}
        <dt>{t('surplusCap')}</dt><dd>{displayQuantity(quote.totalCapAtoms!, quote.assetId)}</dd>
        <dt>{t('surplusNet')}</dt><dd className="chain-quantity">{displayQuantity(quote.netAtoms!, quote.assetId)}</dd>
      </>}
      <dt>{t('surplusSponsor')}</dt><dd>{quote.sponsor}</dd>
      <dt>{t('surplusUntil')}</dt><dd>{new Date(until).toLocaleString(i18n.resolvedLanguage)}</dd>
    </dl>
    {base && quote.responsibility === 'payer' && <p>{t('surplusBaseRemainder')}</p>}
    {expired && <p role="alert">{t('surplusExpired')}</p>}
    {confirm && <>
      <p>{t('surplusConsent')}</p>
      {!base && needsFunding && <label className="surplus-rebuild"><input type="checkbox" checked={acceptFunding} disabled={busy || expired}
        onChange={e => setAcceptFunding(e.target.checked)}/>{t('surplusFundConsent', { symbol, cap: displayQuantity(quote.fundingCapAtoms!, quote.assetId) })}</label>}
      <Button block color="primary" disabled={busy || expired || (needsFunding && !acceptFunding)} onClick={() => confirm(acceptFunding)}>{t('surplusSign')}</Button>
      <Button block fill="none" disabled={busy} onClick={cancel}>{t('surplusCancel')}</Button>
    </>}
  </div>;
}
