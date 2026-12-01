import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { encodeFunctionData, hashTypedData, keccak256, parseAbi, parseSignature, parseUnits,
  recoverTypedDataAddress, stringToHex, toHex } from 'viem';
import { abi, CHAIN_ID, domain, json, ORACLE, oracleAbi, TOKEN, types } from './base-live-core.mjs';

const readJSON = async path => JSON.parse(await readFile(new URL(path, import.meta.url), 'utf8'));
const f = await readJSON('./testdata/base-merchant-usdc.json');
const previous = await readJSON('../../backend/logic/chainreceipt/testdata/base-usdc-beneficiary-deposit.json');
const endpoint = process.env.DEXWALLET_TEST_BASE_DEPOSIT_RPC || 'https://sepolia.base.org';

// This replay uses an expired public authorization and archive RPC reads only.
async function rpc(method, params) {
  const response = await fetch(endpoint, { method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }), signal: AbortSignal.timeout(15000) });
  assert(response.ok, `RPC HTTP ${response.status}: ${method}`);
  const reply = await response.json();
  if (reply.error) throw new Error(`${method}: ${reply.error.message}`);
  assert('result' in reply, `Missing ${method} result`);
  return reply.result;
}

assert.equal(BigInt(await rpc('eth_chainId', [])), BigInt(CHAIN_ID));
const blockAt = height => rpc('eth_getBlockByNumber', [height, false]);
const [sample, final] = await Promise.all([blockAt(toHex(f.block)), blockAt('finalized')]);
assert.equal(sample.hash, f.blockHash);
const expiry = BigInt(f.validBefore);
assert(BigInt(sample.timestamp) < expiry && expiry < BigInt(final.timestamp));
const tag = block => ({ blockHash: block.hash, requireCanonical: true });
const at = tag(sample);
const call = (tx, block = at) => rpc('eth_call', [tx, block]);
const oracle = async (method, argument, block = at) => BigInt(await call({
  to: ORACLE, data: encodeFunctionData({ abi: oracleAbi, functionName: method, args: [argument] }),
}, block));

// The archived sample is for a 292-byte USDC calldata envelope. Use the same
// reference allowance as the existing Base USDC estimator, then simulate the actual call.
const referenceGas = 125823n, unsignedSize = 410n;
const prices = await rpc('eth_feeHistory', ['0x1', sample.number, [50]]);
assert.equal(BigInt(prices.baseFeePerGas[0]), BigInt(sample.baseFeePerGas));
const gasPrice = BigInt(prices.baseFeePerGas[1]) + BigInt(prices.reward[0][0]);
const [l1, operator] = await Promise.all([
  oracle('getL1FeeUpperBound', unsignedSize), oracle('getOperatorFee', referenceGas),
]);
const l2 = referenceGas * gasPrice, cap = l2 + l1 + operator;
for (const [key, value] of Object.entries({ l2, l1, operator, total: cap })) assert.equal(value, BigInt(f.budgetWei[key]));

const ceil = (a, b) => (a + b - 1n) / b;
const ethPrice = parseUnits(f.usdPerEth, 18), usdcPrice = parseUnits(f.usdPerUsdc, 18);
const denominator = 10n ** 12n * usdcPrice; // ETH wei -> USDC millionths at the locked rates.
const principal = ceil(parseUnits(f.orderUsd, 18) * 10n ** 6n, usdcPrice);
const feeBudget = ceil(cap * ethPrice, denominator);
assert.equal(principal + feeBudget, BigInt(f.amountAtoms));

const nonce = keccak256(stringToHex(`dexwallet:merchant:base-sepolia:usdc:${f.orderIdx}:${f.quoteIdx}`));
assert.equal(nonce, f.nonce);
const message = { from: f.authorizer, to: f.payee, value: BigInt(f.amountAtoms), validAfter: 0n, validBefore: expiry, nonce };
const typed = { domain, primaryType: 'ReceiveWithAuthorization',
  types: { ReceiveWithAuthorization: types.TransferWithAuthorization }, message };
assert.equal(hashTypedData(typed), f.digest);
assert.equal(await recoverTypedDataAddress({ ...typed, signature: f.signature }), f.authorizer);
const { v, r, s } = parseSignature(f.signature);
const args = [message.from, message.to, message.value, message.validAfter, message.validBefore, nonce, Number(v), r, s];
const receiveABI = parseAbi(['function receiveWithAuthorization(address,address,uint256,uint256,uint256,bytes32,uint8,bytes32,bytes32)']);
const receive = { from: f.payee, to: TOKEN, data: encodeFunctionData({ abi: receiveABI, functionName: 'receiveWithAuthorization', args }) };
assert.equal(await call(receive), '0x');
await assert.rejects(call({ ...receive, from: f.authorizer }), /caller must be the payee/i);
await assert.rejects(call({ ...receive, data: encodeFunctionData({ abi, functionName: 'transferWithAuthorization', args }) }), /invalid signature/i);
await assert.rejects(call(receive, tag(final)), /authorization is expired/i);
const state = { to: TOKEN, data: encodeFunctionData({ abi, functionName: 'authorizationState', args: [f.authorizer, nonce] }) };
assert.equal(BigInt(await call(state, tag(final))), 0n);
const receiveGas = BigInt(await rpc('eth_estimateGas', [receive, sample.number]));
assert(receiveGas > 0n && receiveGas <= referenceGas);

// A settled deposit provides an independent realized fee. Only its gas costs
// are reused to illustrate merchant change; the merchant sample was never sent.
const receipt = await rpc('eth_getTransactionReceipt', [f.historicalTx]);
assert.equal(receipt.transactionHash, previous.evidence.receipt.transactionHash);
assert.equal(receipt.status, '0x1');
assert.equal((await blockAt(receipt.blockNumber)).hash, receipt.blockHash);
assert(BigInt(receipt.blockNumber) <= BigInt(final.number));
const gasUsed = BigInt(receipt.gasUsed);
const actualFee = gasUsed * BigInt(receipt.effectiveGasPrice) + BigInt(receipt.l1Fee)
  + await oracle('getOperatorFee', gasUsed, tag({ hash: receipt.blockHash }));
const historicalCap = parseUnits(previous.quote.MaxGas, 18);
assert(actualFee < historicalCap && previous.quote.USDPerCoin === f.usdPerUsdc && previous.quote.GasUSDPerCoin === f.usdPerEth);
const historicalBudget = ceil(historicalCap * ethPrice, denominator);
const charged = actualFee * ethPrice / denominator, refund = historicalBudget - charged;
assert.equal(refund, 916n);
const refundABI = parseAbi(['function transfer(address,uint256) returns (bool)']);
const returnChange = { from: f.payee, to: TOKEN, data: encodeFunctionData({ abi: refundABI, functionName: 'transfer', args: [f.authorizer, refund] }) };
assert.equal(BigInt(await call(returnChange)), 1n);
const refundGas = BigInt(await rpc('eth_estimateGas', [returnChange, sample.number]));
assert(refundGas > 0n);
assert.equal((await blockAt(sample.number)).hash, f.blockHash);
console.log(json({ block: f.block, capWei: cap, principalAtoms: principal, feeBudgetAtoms: feeBudget, receiveGas,
  historicalFeeWei: actualFee, historicalBudgetAtoms: historicalBudget, chargedAtoms: charged, refundAtoms: refund, refundGas }));
