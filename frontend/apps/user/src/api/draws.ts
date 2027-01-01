import { decodeData, isRecord, type Decoder } from '@dexwallet/api-client';
import type { DrawRequest, DrawStateData, DrawResultData, DrawListData } from '@dexwallet/api-contract/platform';
import { userRequest } from './account';
const validIdx = (v: unknown) => typeof v === 'string' && /^0\d{16,19}$/.test(v);
export const drawCost = '100';
export const drawTotalWeight = 10_000;
const prizeCount = 7;
const prizeSymbols: Record<string, number> = { small: 2, double: 3, large: 4, top: 7 };
const validAmount = (value: unknown) => typeof value === 'string' && /^(0|[1-9]\d*)\.\d{2}$/.test(value);

function matchesPrize(code: unknown, symbols: unknown) {
  if (typeof code !== 'string' || !Array.isArray(symbols) || symbols.length !== 3 ||
    !symbols.every(s => Number.isInteger(s) && s >= 1 && s <= 7)) return false;
  const ones = symbols.filter(s => s === 1).length;
  if (ones) return code === ['ordinary_one', 'ordinary_two', 'ordinary_three'][ones - 1];
  return Object.hasOwn(prizeSymbols, code) && symbols.every(s => s === prizeSymbols[code]);
}

export function validDrawResult(d: unknown): boolean {
  return isRecord(d) && validIdx(d.idx) && validIdx(d.versionIdx) && validIdx(d.voucherIdx) && d.costPoints === drawCost &&
    typeof d.versionName === 'string' && !!d.versionName.trim() && validAmount(d.rewardUsd) && d.rewardUsd !== '0.00' &&
    typeof d.createdAt === 'string' && Number.isFinite(Date.parse(d.createdAt)) && matchesPrize(d.prizeCode, d.symbols);
}

export const decodeDrawState: Decoder<DrawStateData> = value => {
  const data = decodeData<DrawStateData>(value);
  if (typeof data.available !== 'boolean' || typeof data.points !== 'string' || !/^(0|[1-9]\d*)$/.test(data.points) ||
    !validAmount(data.rewardUsd) || data.costPoints !== drawCost) throw new TypeError('Invalid draw balance or cost');
  if (!data.available) return data;
  const { prizes } = data;
  if (!validIdx(data.versionIdx) || typeof data.versionName !== 'string' || !data.versionName.trim() ||
    typeof data.rtp !== 'string' || !/^\d+(\.\d+)?$/.test(data.rtp) || !/[1-9]/.test(data.rtp) ||
    !Array.isArray(prizes) || prizes.length !== prizeCount ||
    !prizes.every(p => matchesPrize(p.code, p.symbols) && validAmount(p.rewardUsd) && p.rewardUsd !== '0.00' &&
      Number.isInteger(p.weight) && p.weight >= 0) ||
    new Set(prizes.map(p => p.code)).size !== prizes.length || prizes.reduce((total, p) => total + p.weight, 0) !== drawTotalWeight) {
    throw new TypeError('Invalid draw prize table');
  }
  return data;
};
export const decodeDraw: Decoder<DrawResultData> = value => {
  if (!isRecord(value) || !validDrawResult(value.data)) throw new TypeError('Invalid draw result');
  return decodeData<DrawResultData>(value);
};

export function verifyDrawReceipt(result: DrawResultData, request: DrawRequest, state?: DrawStateData) {
  if (result.versionIdx !== request.versionIdx) throw new TypeError('Mismatched draw version');
  // A recovered draw may predate the current prize table or a pause.
  if (!state?.available || request.versionIdx !== state.versionIdx) return;
  const prize = state.prizes.find(p => p.code === result.prizeCode);
  if (result.versionName !== state.versionName || !prize?.weight || prize.rewardUsd !== result.rewardUsd ||
    !prize.symbols.every((symbol, index) => symbol === result.symbols[index])) {
    throw new TypeError('Draw receipt does not match the published prize');
  }
}
export const decodeDrawList: Decoder<DrawListData> = value => {
  const data = decodeData<DrawListData>(value);
  if (!Array.isArray(data.items) || !data.items.every(validDrawResult)) throw new TypeError('Invalid draw history');
  return data;
};
export const getDrawState = (signal: AbortSignal) => userRequest('/v1/user/draw-state', decodeDrawState, { signal });
export const createDraw = (request: DrawRequest, signal: AbortSignal) => userRequest('/v1/user/draws', decodeDraw, { method: 'POST', body: request, signal });
export const drawByRequest = (key: string, signal: AbortSignal) => userRequest(`/v1/user/draws/by-request/${encodeURIComponent(key)}`, decodeDraw, { signal });
export async function getDraw(idx: string, signal: AbortSignal) {
  const result = await userRequest(`/v1/user/draws/${encodeURIComponent(idx)}`, decodeDraw, { signal });
  if (result.idx !== idx) throw new TypeError('Mismatched draw record');
  return result;
}
export const getDraws = (before: string, signal: AbortSignal, limit = 20) =>
  userRequest(`/v1/user/draws?${new URLSearchParams({ before, limit: String(limit) })}`, decodeDrawList, { signal });
