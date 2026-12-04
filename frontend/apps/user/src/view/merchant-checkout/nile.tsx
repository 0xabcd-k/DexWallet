import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantNileTrxPreviewData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { Failure } from '../../auth/context';

export default function NilePreview({ row, userIdx }: { row: MerchantCheckoutData; userIdx: string }) {
  const { t } = useTranslation();
  const [wallets, setWallets] = useState<{ id: string; name: string; address: string }[]>();
  const [selected, setSelected] = useState('');
  const [preview, setPreview] = useState<MerchantNileTrxPreviewData>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const active = useRef<AbortController>();
  useEffect(() => {
    let mounted = true;
    void listWalletRecords(userIdx, nativeCatalog, nativeVault).then(records => {
      const items = records.flatMap(record => {
        const account = record.accounts.find(a => a.network === 'tron');
        return record.available && account && record.state === 'ready'
          ? [{ id: record.walletId, name: record.name, address: account.address }] : [];
      });
      if (mounted) { setWallets(items); setSelected(items[0]?.id ?? ''); }
    }).catch(e => { if (mounted) setError(e); });
    return () => { mounted = false; active.current?.abort(); };
  }, [userIdx]);
  useEffect(() => {
    if (!preview) return;
    const id = setTimeout(() => setPreview(undefined), Math.max(0, preview.expiresAt - Date.now()));
    return () => clearTimeout(id);
  }, [preview]);

  async function estimate() {
    const wallet = wallets?.find(w => w.id === selected);
    if (!wallet || active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined); setPreview(undefined);
    try {
      const q = await userRequest('/v1/user/merchant-checkout/preview-nile-trx', decodeData<MerchantNileTrxPreviewData>, {
        method: 'POST', body: { shareToken: row.shareToken, walletAddress: wallet.address }, signal: controller.signal,
      });
      controller.signal.throwIfAborted();
      if (q.orderIdx !== row.idx || q.amountUsd !== row.amountUsd || q.walletAddress !== wallet.address ||
          !Number.isSafeInteger(q.expiresAt) || q.expiresAt <= Date.now() || q.expiresAt > row.expiresAt) throw new Error('Unexpected Nile merchant estimate');
      setPreview(q);
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { active.current = undefined; if (!controller.signal.aborted) setBusy(false); }
  }

  return <section>
    <p role="status">{t('nileMerchantPreviewOnly')}</p>
    {error !== undefined && <Failure error={error}/>}
    {wallets?.length ? <>
      <label>{t('nileMerchantWallet')} <select value={selected} disabled={busy} onChange={e => { setSelected(e.target.value); setPreview(undefined); setError(undefined); }}>
        {wallets.map(w => <option key={w.id} value={w.id}>{w.name} · {w.address}</option>)}
      </select></label>
      {preview && <><dl>
        <dt>1 TRX</dt><dd>{preview.usdPerTrx} USD</dd>
        <dt>{t('merchantSolPrincipal')}</dt><dd>{preview.principalTrx} TRX</dd>
        <dt>{t('nileMerchantBurn')}</dt><dd>{preview.estimatedBurnTrx} TRX</dd>
        <dt>{t('nileMerchantFullBurn')}</dt><dd>{preview.burnWithoutBandwidthTrx} TRX</dd>
        <dt>{t('nileMerchantTotal')}</dt><dd>{preview.estimatedTotalTrx} TRX</dd>
      </dl>{preview.insufficientBalance && <p role="alert">{t('transferInsufficient')}</p>}</>}
      <Button disabled={busy} onClick={() => void estimate()}>{t('nileMerchantEstimate')}</Button>
    </> : wallets && <p>{t('nileMerchantEmpty')}</p>}
  </section>;
}
