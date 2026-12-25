import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { ApiError } from '@dexwallet/api-client';
import type { BaseSurplusItem, SolSurplusAccess, SolSurplusItem, TonSurplusAccess, TonSurplusItem } from '@dexwallet/api-contract/platform';
import { Failure, RequireAuth, useAuth } from '../../auth/context';
import { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
import { useChainCatalog } from '../chain-transfer/sources';
import { isMerchantTestUsdt, isSolanaBeneficiaryAsset, solanaDepositSOL, solanaDepositUSDC } from '../../api/solana-assets';
import { approveRefund, displayQuantity, displaySOL, needsFundingConsent, listRefunds, proveWallet, quoteRefund } from '../../app/native/chain-transfer/sol-surplus';
import { baseDepositETH, baseDepositUSDC, isBaseDepositETH, isBaseDepositUSDC } from '../../app/native/chain-transfer/base-deposit-asset';
import { approveBaseRefund, displayBase, displayETH, listBaseRefunds, proveBaseWallet, quoteBaseRefund } from '../../app/native/chain-transfer/base-surplus';
import { nativeTonAsset, isNativeTon, isTestUSDTJetton, testJettonAsset, testJettonMaster } from '../../app/native/chain-transfer/ton-deposit-asset';
import { rawTonWithdrawalAddress } from '../../app/native/chain-transfer/ton-withdrawal-address';
import { approveTonRefund, displayTonRefund, listTonRefunds, needsTonFunding, proveTonWallet, quoteTonRefund } from '../../app/native/chain-transfer/ton-surplus';
import { ActiveShortfalls } from './shortfalls';
import { SupplementReceipts } from './supplements';
import '../chain-assets/style.less';
import './style.less';

export default function SolSurplus() {
  const { session } = useAuth();
  const userIdx = session.credential?.idx ?? '';
  return <RequireAuth><WalletPicker key={userIdx} userIdx={userIdx}/></RequireAuth>;
}

export function SolSupplements() {
  const { session } = useAuth();
  const userIdx = session.credential?.idx ?? '';
  return <RequireAuth><WalletPicker key={userIdx} userIdx={userIdx} supplement/></RequireAuth>;
}

export function WalletPicker({ userIdx, supplement = false }: { userIdx: string; supplement?: boolean }) {
  const { t } = useTranslation();
  const { wallets, loading, error, refresh } = useViewingWallets(userIdx);
  const [id, setId] = useState('');
  const [asset, setAsset] = useState(solanaDepositSOL);
  const [active, setActive] = useState(false);
  const catalog = useChainCatalog();
  const project = catalog.networks.find(n => n.enabled && n.testnet && n.id === 'solana-devnet' && n.family === 'solana')
    ?.assets.find(a => isSolanaBeneficiaryAsset(a) && isMerchantTestUsdt(a.id));
  const base = isBaseAsset(asset);
  const ton = isTonAsset(asset);
  const tonAssets = catalog.networks.find(n => n.enabled && n.testnet && n.id === 'ton-testnet' && n.family === 'ton')?.assets;
  const baseAssets = catalog.networks.find(n => n.enabled && n.testnet && n.id === 'base-sepolia' && n.family === 'base')?.assets;
  const options = wallets.flatMap(w => {
    const address = w.accounts.find(a => a.network === (ton ? 'ton-testnet' : base ? 'base' : 'solana'))?.address;
    return w.source === 'local' && address ? [{ id: w.id, name: w.name, address: ton ? rawTonWithdrawalAddress(address) : base ? address.toLowerCase() : address }] : [];
  });
  const canPay = supplement && (ton || base || asset === solanaDepositSOL || asset === solanaDepositUSDC || asset === project?.id);
  const paying = canPay && active;
  const currency = asset === nativeTonAsset ? 'TON' : asset === baseDepositETH ? 'ETH' : asset === solanaDepositSOL ? 'SOL' : asset === baseDepositUSDC || asset === solanaDepositUSDC ? 'USDC' : t('merchantTestUsdt');
  const selected = options.find(w => w.id === id) ?? options[0];
  return <section className="chain-assets surplus">
    <label htmlFor="refund-asset">{t(supplement ? 'supplementAsset' : 'surplusAsset')}</label>
    <select id="refund-asset" value={asset} onChange={e => { setActive(false); setAsset(e.target.value); }}>
      <option value={solanaDepositSOL}>SOL</option>
      <option value={solanaDepositUSDC}>USDC</option>
      {project && <option value={project.id}>{t('merchantTestUsdt')}</option>}
      {baseAssets?.some(isBaseDepositETH) && <option value={baseDepositETH}>{t('chainNetwork_base-sepolia')} · ETH</option>}
      {baseAssets?.some(isBaseDepositUSDC) && <option value={baseDepositUSDC}>{t('chainNetwork_base-sepolia')} · USDC</option>}
      {tonAssets?.some(isTestUSDTJetton) && <option value={testJettonAsset}>{t('chainNetwork_ton-testnet')} · {t('merchantTestUsdt')}</option>}
      {tonAssets?.some(isNativeTon) && <option value={nativeTonAsset}>{t('chainNetwork_ton-testnet')} · TON</option>}
    </select>
    {!supplement && project && asset === project.id && <p className="chain-address">{t('surplusMint')} · {project.contract}</p>}
    {catalog.error !== undefined && <><Failure error={catalog.error}/><Button onClick={catalog.retry}>{t('common:retry')}</Button></>}
    {canPay && <div className="asset-actions">
      <Button color={active ? 'default' : 'primary'} aria-pressed={!active} onClick={() => setActive(false)}>{t('shortfallLink')}</Button>
      <Button color={active ? 'primary' : 'default'} aria-pressed={active} onClick={() => setActive(true)}>{t('shortfallPay', { currency })}</Button>
    </div>}
    <p className="chain-testnet">{supplement && t(ton ? 'chainNetwork_ton-testnet' : base ? 'chainNetwork_base-sepolia' : 'chainNetwork_solana-devnet') + ' · '}{t(paying ? 'shortfallIntro' : supplement ? 'supplementIntro' : asset === testJettonAsset ? 'surplusJettonIntro' : ton ? 'surplusTonIntro' : asset === baseDepositUSDC ? 'surplusUsdcIntro' : base ? 'surplusBaseIntro' : 'surplusIntro', { currency })}</p>
    {paying && !base && !ton && asset !== solanaDepositSOL && <p>{t('shortfallAccounts')}</p>}
    {loading && <p role="status">{t('common:loading')}</p>}
    {error !== undefined && <><Failure error={error}/><Button onClick={refresh}>{t('common:retry')}</Button></>}
    {!loading && !selected && <><p>{t(ton ? 'surplusTonNoWallet' : base ? 'surplusBaseNoWallet' : 'surplusNoWallet')}</p><Link to="/local-wallets">{t('localWallets')}</Link></>}
    {selected && <>
      <label htmlFor="refund-wallet">{t('surplusWallet')}</label>
      <select id="refund-wallet" value={selected.id} onChange={e => setId(e.target.value)}>
        {options.map(w => <option key={w.id} value={w.id}>{w.name} · {w.address.slice(-6)}</option>)}
      </select>
      <p className="chain-address">{selected.address}</p>
      {paying ? <ActiveShortfalls key={selected.id + selected.address + asset} asset={asset} userIdx={userIdx} id={selected.id} wallet={selected.address}/> : supplement
        ? <SupplementReceipts key={selected.id + selected.address + asset} asset={asset} userIdx={userIdx} id={selected.id} wallet={selected.address}/>
        : <Refunds key={selected.id + selected.address + asset} asset={asset} userIdx={userIdx} id={selected.id} wallet={selected.address}/>}
    </>}
  </section>;
}

type Item = SolSurplusItem | BaseSurplusItem | TonSurplusItem;
const isTonProof = (access: SolSurplusAccess | TonSurplusAccess): access is TonSurplusAccess => 'publicKey' in access;
const isTonAsset = (asset: string) => asset === nativeTonAsset || asset === testJettonAsset;
const isTonItem = (item: Item): item is TonSurplusItem => isTonAsset(item.assetId);

const isBaseAsset = (asset: string) => asset === baseDepositETH || asset === baseDepositUSDC;
const isBaseItem = (item: Item): item is BaseSurplusItem => isBaseAsset(item.assetId);

function Refunds({ userIdx, id, wallet, asset }: { userIdx: string; id: string; wallet: string; asset: string }) {
  const { t } = useTranslation();
  const [proof, setProof] = useState<SolSurplusAccess | TonSurplusAccess>();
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
      const base = isBaseAsset(asset);
      const access: SolSurplusAccess | TonSurplusAccess = proof ?? await (isTonAsset(asset) ? proveTonWallet(userIdx, id, wallet, signal, asset) : base ? proveBaseWallet(userIdx, id, wallet, asset, signal) : proveWallet(userIdx, id, wallet, asset, signal));
      signal.throwIfAborted();
      const data = await (isTonProof(access) ? listTonRefunds(access, next, signal) : base ? listBaseRefunds(access, next, signal) : listRefunds(access, next, signal));
      setResult(data); setPage(next); setProof(access); setQuote(undefined); setNeedsRefresh(false);
    });
  }
  function confirm(item: Item, terms: Item, acceptFunding: boolean) {
    void run(async signal => {
      // A lost acknowledgement may hide an accepted signature. Read the case before signing again.
      setNeedsRefresh(true);
      let accepted: Item;
      if (isTonItem(terms) && isTonItem(item)) {
        accepted = await approveTonRefund(userIdx, id, wallet, item, terms, signal, acceptFunding);
      } else if (isBaseItem(terms) && isBaseItem(item)) {
        accepted = await approveBaseRefund(userIdx, id, wallet, item, terms, signal);
      } else if (!isTonItem(terms) && !isTonItem(item) && !isBaseItem(terms) && !isBaseItem(item)) {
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
      const ton = isTonItem(item);
      const base = isBaseItem(item);
      const quantity = ton ? displayTonRefund : base ? displayBase : displayQuantity;
      return <article key={item.eventIdx}>
        <h2>{t('surplus_' + item.state)}</h2>
        <dl>
          <dt>{t(item.returnKind ? 'refund_' + item.returnKind : 'surplusOriginal')}</dt><dd>{quantity(ton && item.assetId === nativeTonAsset ? item.excessNano! : item.excessAtoms!, item.assetId)}</dd>
          <dt>{t('surplusCharged')}</dt><dd>{quantity(ton && item.assetId === nativeTonAsset ? item.chargedNano! : item.chargedAtoms!, item.assetId)}</dd>
          <dt>{t('surplusPending')}</dt><dd>{quantity(ton && item.assetId === nativeTonAsset ? item.pendingNano! : item.pendingAtoms!, item.assetId)}</dd>
          {ton && item.sentNano && <>
            <dt>{t('surplusTonSend')}</dt><dd>{displayTonRefund(item.sentNano)}</dd>
            <dt>{t('surplusTonGain')}</dt><dd className="chain-quantity">{displayTonRefund(item.gainNano!)}</dd>
          </>}
          {ton && item.lastFeeNano && <><dt>{t('surplusLastFee')}</dt><dd>{displayTonRefund(item.lastFeeNano)}</dd></>}
          {ton && item.lastFundingNano && item.lastFundingNano !== '0' && <><dt>{t('surplusJettonFunded')}</dt><dd>{displayTonRefund(item.lastFundingNano)}</dd></>}
          {item.sentAtoms && <><dt>{t('surplusSent')}</dt><dd className="chain-quantity">{quantity(item.sentAtoms, item.assetId)}</dd></>}
          {base && item.lastFeeWei && <><dt>{t('surplusLastFee')}</dt><dd>{displayETH(item.lastFeeWei)}</dd></>}
          {!base && !ton && item.lastFundingLamports && item.lastFundingLamports !== '0' && <><dt>{t('surplusPaidFunding')}</dt><dd>{displaySOL(item.lastFundingLamports)}</dd></>}
          {!base && !ton && item.lastFeeLamports && <><dt>{t('surplusLastFee')}</dt><dd>{displaySOL(item.lastFeeLamports)}</dd></>}
        </dl>
        {(base || ton) && item.state === 'residual' && <p>{t('surplusBaseRemainder')}</p>}
        <details><summary>{t('surplusEvidence')}</summary><dl>
          <dt>{t(ton ? 'surplusTonIncoming' : base ? 'surplusBaseIncoming' : 'surplusIncoming')}</dt><dd>{item.incoming}{!base && !ton && '/' + item.instruction}</dd>
          {base && item.contract && <><dt>{t('surplusLog')}</dt><dd>{item.logIndex}</dd><dt>{t('surplusContract')}</dt><dd>{item.contract}</dd></>}
          <dt>{t('surplusCollector')}</dt><dd>{item.collector}</dd>
          {item.outgoing && <><dt>{t(ton ? 'surplusTonOutgoing' : base ? 'surplusBaseOutgoing' : 'surplusOutgoing')}</dt><dd>{item.outgoing}</dd></>}
        </dl></details>
        {item.responsibility && <p>{t('surplus_' + item.responsibility)}</p>}
        {item.state === 'ready' && !terms && <Button block disabled={!proof || busy || needsRefresh}
          onClick={() => proof && run(async signal => {
            if (ton && 'publicKey' in proof) setQuote(await quoteTonRefund(proof, item, signal));
            else if (!ton) setQuote(await (base ? quoteBaseRefund(proof, item, signal) : quoteRefund(proof, item, signal)));
          })}>{t('surplusQuote')}</Button>}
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
  const base = isBaseItem(quote);
  const ton = isTonItem(quote);
  const jetton = ton && quote.assetId === testJettonAsset;
  const needsFunding = ton ? needsTonFunding(quote) : !base && needsFundingConsent(quote);
  const symbol = !base && quote.assetId === solanaDepositUSDC ? 'USDC' : t('merchantTestUsdt');
  const until = quote.validUntil! * 1000;
  const [expired, setExpired] = useState(Date.now() >= until);
  useEffect(() => {
    const timer = window.setTimeout(() => setExpired(true), Math.max(0, until - Date.now()));
    return () => window.clearTimeout(timer);
  }, [until]);
  return <div className="surplus-terms">
    <dl>
      {jetton ? <>
        <dt>{t('surplusRates')}</dt><dd>TON/USD {quote.tonUsd} · USDT/USD {quote.usdtUsd}</dd>
        <dt>{t('surplusJettonMaster')}</dt><dd>{testJettonMaster}</dd>
        <dt>{t('surplusJettonFee')}</dt><dd>{displayTonRefund(quote.estimatedFeeNano!)}</dd>
        {quote.estimatedFundingNano !== '0' && <><dt>{t('surplusJettonFunding')}</dt><dd>{displayTonRefund(quote.estimatedFundingNano!)}</dd></>}
        <dt>{t('surplusJettonBudget')}</dt><dd>{displayTonRefund(quote.budgetNano!)}</dd>
        <dt>{t('surplusJettonLimit')}</dt><dd>{displayTonRefund(String(BigInt(quote.totalCapAtoms!) - BigInt(quote.chargedAtoms!)), quote.assetId)}</dd>
        <dt>{t('surplusJettonTotal')}</dt><dd>{displayTonRefund(quote.totalCapAtoms!, quote.assetId)}</dd>
        <dt>{t('surplusNet')}</dt><dd className="chain-quantity">{displayTonRefund(quote.sendAtoms!, quote.assetId)}</dd>
      </> : ton ? <>
        <dt>{t('surplusTonBudget')}</dt><dd>{displayTonRefund(quote.budgetNano!)}</dd>
        <dt>{t('surplusCap')}</dt><dd>{displayTonRefund(quote.totalCapNano!)}</dd>
        <dt>{t('surplusTonSend')}</dt><dd>{displayTonRefund(quote.sendNano!)}</dd>
        <dt>{t('surplusTonEstimate')}</dt><dd className="chain-quantity">{displayTonRefund(quote.estimatedGainNano!)}</dd>
      </> : base ? <>
        <dt>{t('surplusBaseBudget')}</dt><dd>{displayETH(quote.budgetWei!)}</dd>
        {quote.assetId === baseDepositUSDC && <>
          <dt>{t('surplusRates')}</dt><dd>ETH/USD {quote.ethUsd} · USDC/USD {quote.usdcUsd}</dd>
          <dt>{t('surplusUsdcBudget')}</dt><dd>{displayBase(quote.responsibility === 'payer' ? quote.budgetAtoms! : '0', quote.assetId)}</dd>
          <dt>{t('surplusContract')}</dt><dd>{quote.contract}</dd>
          <dt>{t('surplusLog')}</dt><dd>{quote.logIndex}</dd>
        </>}
        <dt>{t('surplusCap')}</dt><dd>{displayBase(quote.totalCapAtoms!, quote.assetId)}</dd>
        <dt>{t('surplusNet')}</dt><dd className="chain-quantity">{displayBase(quote.netAtoms!, quote.assetId)}</dd>
      </> : <>
        <dt>{t('surplusFee')}</dt><dd>{displaySOL(quote.feeLamports!)}</dd>
        {quote.assetId !== solanaDepositSOL && <>
          <dt>{t('surplusRates')}</dt><dd>SOL/USD {quote.solUsd} · {symbol}/USD {quote.tokenUsd ?? quote.usdcUsd}</dd>
          <dt>{t('surplusTokenFee', { symbol })}</dt><dd>{displayQuantity(String(BigInt(quote.totalCapAtoms!) - BigInt(quote.chargedAtoms)), quote.assetId)}</dd>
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
    {jetton ? <p>{t('surplusJettonHelp')}</p> : ton && <p>{t('surplusTonReceive')}</p>}
    {(base || ton) && quote.responsibility === 'payer' && <p>{t('surplusBaseRemainder')}</p>}
    {expired && <p role="alert">{t('surplusExpired')}</p>}
    {confirm && (jetton || quote.returnKind) && quote.executionEnabled !== true ? <>
      <p>{t('surplusJettonPreview')}</p>
      <Button block fill="none" disabled={busy} onClick={cancel}>{t('surplusCancel')}</Button>
    </> : confirm && <>
      <p>{t(ton ? 'surplusTonConsent' : 'surplusConsent')}</p>
      {jetton && needsFunding && <label className="surplus-rebuild"><input type="checkbox" checked={acceptFunding} disabled={busy || expired}
        onChange={e => setAcceptFunding(e.target.checked)}/>{t('surplusJettonConsent')}</label>}
      {!ton && !base && needsFunding && <label className="surplus-rebuild"><input type="checkbox" checked={acceptFunding} disabled={busy || expired}
        onChange={e => setAcceptFunding(e.target.checked)}/>{t('surplusFundConsent', { symbol, cap: displayQuantity(quote.fundingCapAtoms!, quote.assetId) })}</label>}
      <Button block color="primary" disabled={busy || expired || (needsFunding && !acceptFunding)} onClick={() => confirm(acceptFunding)}>{t('surplusSign')}</Button>
      <Button block fill="none" disabled={busy} onClick={cancel}>{t('surplusCancel')}</Button>
    </>}
  </div>;
}
