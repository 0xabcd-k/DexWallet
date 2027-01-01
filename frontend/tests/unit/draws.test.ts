import { describe, expect, it } from 'vitest';
import { decodeDraw, decodeDrawList, decodeDrawState, verifyDrawReceipt } from '../../apps/user/src/api/draws';
import { readDraw, drawStoragePrefix } from '../../apps/user/src/view/draws/pending';
const result = { idx: '03333333333333333', versionIdx: '04444444444444444', versionName: 'candidate_v1', costPoints: '100', prizeCode: 'ordinary_one', rewardUsd: '0.08', symbols: [1,5,6], voucherIdx: '05555555555555555', createdAt: '2026-11-15T00:00:00Z' };
describe('draw settlement boundary', () => {
  it('accepts a settled result and rejects malformed money, cost or prize presentation', () => {
    expect(decodeDraw({ data: result })).toEqual(result);
    for (const patch of [{ rewardUsd: '-1.00' }, { costPoints: '99' }, { symbols: [1,1,1] }, { symbols: [1,8,1] }, { prizeCode: 'unknown' }, { createdAt: 'unknown' }, { voucherIdx: '' }]) {
      expect(() => decodeDraw({ data: { ...result, ...patch } })).toThrow();
    }
  });
  it('keeps malformed rows out of history and rejects a draw cost different from the confirmation', () => {
    const bad = { ...result, symbols: [7, 7, 7] };
    expect(() => decodeDrawList({ data: { items: [result, bad], nextCursor: '' } })).toThrow();
    const state = { available: false, points: '120', rewardUsd: '0.08', costPoints: '100', prizes: [] };
    expect(decodeDrawState({ data: state })).toEqual(state);
    expect(() => decodeDrawState({ data: { ...state, costPoints: '200' } })).toThrow();
  });
  it('matches a receipt to its own version, positive weight, amount and exact reel order', () => {
    const { versionIdx, versionName, costPoints, rewardUsd, symbols } = result;
    const request = { requestKey: 'draw_original_request', versionIdx };
    const prize = { code: result.prizeCode, weight: 1500, rewardUsd, symbols };
    const table = { available: true, versionIdx, versionName, costPoints, points: '120', rewardUsd: '0.00', rtp: '0.95', prizes: [prize] };
    expect(() => verifyDrawReceipt(result, request, table)).not.toThrow();
    for (const patch of [{ rewardUsd: '1.00' }, { symbols: [1, 6, 5] }, { versionName: 'another' }, { versionIdx: '03333333333333333' }]) {
      expect(() => verifyDrawReceipt({ ...result, ...patch }, request, table)).toThrow();
    }
    expect(() => verifyDrawReceipt(result, request, { ...table, prizes: [{ ...prize, weight: 0 }] })).toThrow();
    const newer = { ...table, versionIdx: '06666666666666666', prizes: [{ ...prize, rewardUsd: '0.15' }] };
    expect(() => verifyDrawReceipt(result, request, newer)).not.toThrow();
  });
  it('restores the original version and key, scoped to the product user', () => {
    const request = { requestKey: 'draw_original_request', versionIdx: result.versionIdx }; const store = new Map([[drawStoragePrefix + 'a', JSON.stringify(request)]]);
    const storage = { getItem: (k: string) => store.get(k) ?? null };
    expect(readDraw(storage, 'a')).toEqual(request); expect(readDraw(storage, 'b')).toBeUndefined();
    store.set(drawStoragePrefix + 'a', JSON.stringify({ ...request, versionIdx: 'wrong' })); expect(() => readDraw(storage, 'a')).toThrow();
  });
});
