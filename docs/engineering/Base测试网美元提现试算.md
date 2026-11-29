# Base Sepolia 本人 ETH 提现试算

Android App 的余额提现页可以用美元总额试算 Base Sepolia 原生 ETH 的到账金额。此阶段开放只读试算，用户美元保持可用。费用决议覆盖 A05 本人美元余额提 Base Sepolia ETH。[逐项审核记录](../design/链上资金费用逐项审核.md)

## App 入口与配置

`GET /v1/user/withdrawal-channel` 返回可选的 `baseEthPreviewEnabled`。选择 Base ETH 后，App 调用 `POST /v1/user/withdrawals/base-eth-preview`，请求体为 `{"recipient":"0x…","totalUsd":"5.00"}`。返回收款地址、总额上限、预计到账 ETH、预计费用、费用预算、预计实际美元扣款、ETH/USD 行情来源和到期时间。修改金额或地址会清除旧结果。独立接口只读，普通提现建单接口尚未接受 Base ETH。Mini App 继续提供下载引导和本人账单。

在已有 local/dev 测试服务上设置下列参数。Base 可单独启用，Solana 写入仍需原有的平台钱包和风控配置。省略 Base 平台地址即关闭试算。

```yaml
Withdrawal:
  BaseETHPreviewTreasury: "0xa59c992aa84657df4ebff6f04e11a1632f6db1fa"
  MinUSD: "5"
  MaxUSD: "25"
```

在 `ChainAssets.Networks` 中配置 `base-sepolia` 节点，报价表中配置 `base-sepolia:eth`，沿用用户鉴权和 Redis 限流。实网验证的 `ChainAssets.Timeout` 为 25 秒，此接口与前端请求的时限为 30 秒。行情沿用已有的 Kraken 快照或有有效期的隔离测试价表，过期行情不能出价。[测试网行情配置](测试网充值报价.md)

## ETH 净额与费用

节点须返回 Base Sepolia 链 ID 84532。试算读取新鲜区块，余额、收款地址代码、模拟执行和预言机读取均按该规范区块哈希进行。首批验证普通平台 EOA 发起的单笔原生 ETH 转账，收款端覆盖无代码地址和项目已验证的 EIP-7702 委托钱包代码。输入地址通过格式和校验和检查。试算本身不能证明收款地址属于当前用户。

- **L2 执行费**取本区块费率历史中的下一块基础费与优先费中位数。试算预算使用二倍下一块基础费加优先费作为每 Gas 上限。这是此轮本地测试的预算参数。
- **L1 数据费**先按包含总额的未签名类型 2 交易长度，请求预言机的 `getL1FeeUpperBound`。扣除预算确定净额后，用实际收款地址、净额、nonce 和费率构造未签名交易，调用 `getL1Fee` 取得预估值。该区块给出的估值会随链上费率变化。[GasPriceOracle 合约](https://github.com/ethereum-optimism/optimism/blob/develop/packages/contracts-bedrock/src/L2/GasPriceOracle.sol)
- **运营费**将模拟 Gas 用量传给同一区块的 `getOperatorFee`。节点明确返回零时才按零计。服务端按固定净额和 Gas 上限再次模拟，若 Gas 用量改变则拒绝这次试算。平台钱包余额须能同时覆盖净额与预算。
- **授权范围**将美元总额按原 ETH/USD 汇率换算成整数 wei，向下取整，再减去费用预算得到固定净额。预计美元扣款以净额与预计费用合计后向下取到美分。成功结算时须以原单实际费和预算两者较小值替换预计费用，未用美元退回原余额。普通最终失败仅按已授权实耗收回费用，平台原因扣款为零。链上结果未知时不计算应扣或应退款项。

## 验证与下一批

2026-11-29，区块 65209911 上以 $10,000/ETH 的固定测试价试算 $5.00。平台钱包余额约 0.00098518 ETH，收款人为项目此前测试过的委托钱包。模拟用量为 21,220 Gas。预计 L2 执行费 127,320,000,000 wei，L1 数据费 31,559,886,352 wei，运营费为零。预计合计 158,879,886,352 wei，费用预算为 264,979,886,352 wei，净额为 **0.000499735020113648 ETH**。按预计费用折合美元为 $4.998939，账本精度下预计扣 $4.99。此次调用没有出款、冻结或扣款。[测试网区块](https://sepolia.basescan.org/block/65209911) · [节点请求、结果与报价](../../backend/logic/chainassets/testdata/base-eth-withdrawal-preview.json)

同日以相同输入在区块 65212445 再次试算。L2 执行费和运营费与首次相同，L1 数据费变为 35,704,568,383 wei，预计总费为 163,024,568,383 wei，净额变为 0.000499730875431617 ETH。两次均满足净额与费用预算之和等于 500,000,000,000,000 wei。[复测区块](https://sepolia.basescan.org/block/65212445)

使用 `DEXWALLET_TEST_BASE_ETH_WITHDRAWAL_PREVIEW=1 go test -count=1 -tags=integration -run '^TestLiveBaseETHWithdrawalPreview$' -v ./logic/chainassets` 在 backend 目录重复只读试算。区块、费用和净额会随网络变化。HTTP 集成测试重放采集结果，并检查缺失费用、额度不足、错误网络及过期报价的拒绝行为。美元核算测试另用此前 5.3 已确认的 1,000 wei 转账回执验证了 126,330,000,163 wei 实耗，再以隔离账目验证失败责任、扣费上限和退回金额。[历史出款回执](../../backend/logic/chainreceipt/testdata/base-payout-eth.json)

下一批将用户确认的净额、费用上限和汇率持久化到本人提现单，并接入原单冻结、平台签名、原哈希恢复及按实耗核销或释放。接入后再验证完整的 Base 提现与美元账单。
