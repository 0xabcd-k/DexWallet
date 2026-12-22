import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';

// Quoting handles separators and newlines. Neutralize spreadsheet formulas
// even when a merchant-supplied title starts with whitespace or a control.
function csvCell(value: string) {
  const safe = /^[\s\u0000-\u001f]*[=+@\-＝＋＠－]/u.test(value) ? "'" + value : value;
  return '"' + safe.replaceAll('"', '""') + '"';
}

// Only machine-formatted USD deltas may begin with a minus sign.
export function csvFile(rows: string[][], signedFrom?: number) {
  const csv = rows.map(row => row.map((value, i) =>
    signedFrom !== undefined && i >= signedFrom && /^-?\d+\.\d{2}$/.test(value) ? value : csvCell(value)).join(',')).join('\r\n');
  return new Blob(['\ufeff', csv, '\r\n'], { type: 'text/csv;charset=utf-8' });
}

interface CsvProps<T> {
  path: string;
  name: string;
  empty: string;
  file: (items: T[], t: ReturnType<typeof useTranslation>['t']) => Blob;
}

export function CsvExport<T>({ path, name, empty, file }: CsvProps<T>) {
  const { client } = useAuth(), { t } = useTranslation();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [result, setResult] = useState<{ count: number; limit: number; url?: string }>();
  const request = useRef<AbortController>();
  useEffect(() => () => request.current?.abort(), []);
  useEffect(() => () => { if (result?.url) URL.revokeObjectURL(result.url); }, [result]);
  async function generate() {
    const c = new AbortController();
    request.current = c;
    setBusy(true); setResult(undefined); setError(undefined);
    try {
      const data = await client.request(path, decodeData<{ state: string; limit: number; items: T[] }>, { signal: c.signal });
      if (c.signal.aborted) return;
      if (data.state === 'too_many') setResult({ count: 0, limit: data.limit });
      else if (data.state === 'ready') {
        const count = data.items.length;
        setResult(count ? { count, limit: 0, url: URL.createObjectURL(file(data.items, t)) } : { count, limit: 0 });
      } else throw new Error('Unexpected export status');
    } catch (e) { if (!c.signal.aborted) setError(e); }
    finally { if (!c.signal.aborted) setBusy(false); }
  }
  return <div className="bo-order-export">
    <Button loading={busy} onClick={() => void generate()}>{t(busy ? 'omGenerating' : 'omExport')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {result && <span role="status">{result.url
      ? <a href={result.url} download={name}>{t('omDownload', { total: result.count })}</a>
      : result.limit ? t('omTooMany', { limit: result.limit }) : t(empty)}</span>}
  </div>;
}
