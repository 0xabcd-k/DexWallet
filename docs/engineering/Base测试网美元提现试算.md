# Base Sepolia 本人 ETH 与 USDC 提现

Android App 的余额提现页可以用美元总额试算 Base Sepolia 原生 ETH 的到账金额。本地测试环境可单独开放试算，也可以启用测试网建单、冻结及测试网出款。费用决议覆盖 A05 本人美元余额提 Base Sepolia ETH。[逐项审核记录](../design/链上资金费用逐项审核.md)

## App 入口与配置

`GET /v1/user/withdrawal-channel` 返回可选的 `baseEthPreviewEnabled`。选择 Base ETH 后，App 调用 `POST /v1/user/withdrawals/base-eth-preview`，请求体为 `{"recipient":"0x…","totalUsd":"5.00"}`。返回收款地址、总额上限、预计到账 ETH、预计费用、费用预算、预计实际美元扣款、ETH/USD 行情来源和到期时间。修改金额或地址会清除旧结果。独立接口只读，仅配置试算时，普通建单接口拒绝 Base ETH。Mini App 继续提供下载引导和本人账单。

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

## 只读试算验证

2026-11-29，区块 65209911 上以 $10,000/ETH 的固定测试价试算 $5.00。平台钱包余额约 0.00098518 ETH，收款人为项目此前测试过的委托钱包。模拟用量为 21,220 Gas。预计 L2 执行费 127,320,000,000 wei，L1 数据费 31,559,886,352 wei，运营费为零。预计合计 158,879,886,352 wei，费用预算为 264,979,886,352 wei，净额为 **0.000499735020113648 ETH**。按预计费用折合美元为 $4.998939，账本精度下预计扣 $4.99。此次调用没有出款、冻结或扣款。[测试网区块](https://sepolia.basescan.org/block/65209911) · [节点请求、结果与报价](../../backend/logic/chainassets/testdata/base-eth-withdrawal-preview.json)

同日以相同输入在区块 65212445 再次试算。L2 执行费和运营费与首次相同，L1 数据费变为 35,704,568,383 wei，预计总费为 163,024,568,383 wei，净额变为 0.000499730875431617 ETH。两次均满足净额与费用预算之和等于 500,000,000,000,000 wei。[复测区块](https://sepolia.basescan.org/block/65212445)

使用 `DEXWALLET_TEST_BASE_ETH_WITHDRAWAL_PREVIEW=1 go test -count=1 -tags=integration -run '^TestLiveBaseETHWithdrawalPreview$' -v ./logic/chainassets` 在 backend 目录重复只读试算。区块、费用和净额会随网络变化。HTTP 集成测试重放采集结果，并检查缺失费用、额度不足、错误网络及过期报价的拒绝行为。美元核算测试另用此前 5.3 已确认的 1,000 wei 转账回执验证了 126,330,000,163 wei 实耗，再以隔离账目验证失败责任、扣费上限和退回金额。[历史出款回执](../../backend/logic/chainreceipt/testdata/base-payout-eth.json)

## 建单、确认与签名

在上方 Base Sepolia 配置之外，将 `Withdrawal.EnableBaseETH` 设为 `true`，按其他测试提现通道配置 `Withdrawal.Risk` 的显式 mock 策略。数据库升级到 business 54。App 读取通道的 `baseEthEnabled`，进入建单模式后调用 `POST /v1/user/withdrawals/quote`，传入资产 `base-sepolia:eth`、收款地址和美元上限。报价单持久保存原汇率、ETH 净额、预计费和费用上限。用户确认须回传 `failureFeeRule=a05_base_eth_v1`。后台在同一数据库事务中占用美元总额并记录风控决定。待审核和待执行的单据仍可取消。

签名前用当前区块重新模拟原收款地址和原 ETH 净额，并核对汇率、链、付款人、收款钱包代码和待用 nonce。按原预算扣除当前的 L1 和运营费后计算可用的 L2 费率上限。汇率改变、收款钱包不再受支持或预算已不足以覆盖当前费用时，释放原冻结并提示重新报价。节点临时不可用时保留原单等待复核。签名与占用 nonce、保存原交易哈希及关联提现单在同一事务提交。只有提交后的原签名可进入恢复调度。

显式签名工具只读取 local/dev 隔离测试库和专用 Base Sepolia 测试密钥。以下命令在 backend 目录执行，`-total-usd` 须为两位小数。恢复可单独运行，无需签名密钥。

```bash
go run ./tools/base_withdrawal_sepolia -f "$config" -order "$idx" -action authorize -recipient "$recipient" -total-usd 5.00 -sponsor-key-file "$test_key_file"
go run ./tools/base_withdrawal_sepolia -f "$config" -order "$idx" -action step
```

配置相同平台公钥的 `BaseRecovery.Sender` 后，后台可以接手已签名或已广播订单。它从数据库读取原交易，校验签名、地址、链 ID、金额及原哈希。只有原交易和回执均不存在且待用 nonce 仍吻合时，才允许重播同一组签名字节。[Base 恢复配置](Base平台出款执行.md#自动恢复与人工复查)

## 结算和原单账单

| 原交易的链上结果 | 美元账本处理 |
|---|---|
| 已广播或已入块，仍在等待最终确认 | 保留整笔冻结，继续按原哈希核查 |
| 最终成功 | 核对收款地址与净额，将实际费限制在授权上限内，与本金按原汇率合计后向下取到美分。一张核销凭证扣除实际美元并将其余部分转回用户可用余额 |
| 最终失败且实际 Gas 可核验 | 立即释放本金及超出可扣费用的冻结。可扣费用不足一美分时全额释放。其余转入失败审核，普通失败核销授权内实耗，平台原因释放剩余费用冻结 |
| 费用证据缺失、区块或交易矛盾 | 保留冻结，记录复核原因 |

成功或失败都要核对回执对应的规范区块、最终区块高度、L2 执行费、L1 数据费及历史运营费。失败核验还要求交易执行已回滚、回执没有事件。提现订单、凭证及出款最终状态原子提交。App 和本人账单显示 ETH 费用单位、实际扣款、退回金额和 BaseScan 原交易链接。Mini App 仅开放本人账单查看。

专用测试入口为 `TestBaseETHWithdrawalSepoliaRoundTrip`。首次运行给出专用的 `DEXWALLET_TEST_BASE_WITHDRAWAL_STATE` 路径和 `DEXWALLET_TEST_BASE_WITHDRAWAL_KEY_FILE`，并显式配置项目的独立 MySQL 测试账号。测试在独立账本使用固定的 $10,000/ETH 和 $5.00 总额，收款人为已验证的项目测试钱包。重启时使用同一状态文件，根据原哈希恢复，无需再提供密钥。

```bash
go test -count=1 -tags=integration -timeout=29m -run '^TestBaseETHWithdrawalSepoliaRoundTrip$' -v ./tests/integration
```

### 测试网出款与账本核对

2026-11-29，测试用户在独立账本确认 $5.00，原单汇率为固定测试价 $10,000/ETH。收款钱包最终收到 0.000499733939978406 ETH。网络费用预算为 266,060,021,594 wei，实际使用 21,055 Gas，L2 执行费 105,275,000,000 wei，L1 数据费 32,640,021,594 wei，运营费为零。实际总费用为 137,915,021,594 wei，折合 $0.00137915021594。净额与实耗合计 $4.99871855，按美分向下取整，原单扣 $4.99，退回 $0.01。此价格仅用于验证报价和账本舍入。[Base Sepolia 交易](https://sepolia.basescan.org/tx/0x6c7b623b03f0069e01078a7987f1b4ee1fb3889f8520218d6254a8e918378f5f)

出款进入区块 65215842 后重启恢复进程。新进程使用同一状态文件和原哈希，在无需私钥的情况下等到最终确认。复查得到广播一次、核销凭证一张、美元冻结归零。可用公开回执离线复验链上金额及费用分项。另在独立 MySQL 账本中模拟最终失败，普通责任扣 $0.02、退 $4.98，平台责任退回全部 $5.00。费用缺失和区块尚未最终确认时仍保留 $5.00 冻结。[公开回执与区块证据](../../backend/logic/chainreceipt/testdata/base-eth-withdrawal-sepolia.json)


## 本人 USDC 提现试算

App 可在余额提现页选择 Base Sepolia USDC，输入本人收款地址和美元总支出上限，查看 USDC 净到账、预计 ETH 网络费、ETH 费用上限、预计美元扣款和两项原单汇率。修改输入须重新试算。仅开启试算时，美元余额保持可用。开启下文的出款开关后，App 改为建单并请求用户确认费用。[三条已审核规则](../design/链上资金费用逐项审核.md)

在上文 local/dev Base 配置中设置 `Withdrawal.EnableBaseUSDCPreview: true`，配置平台 EOA、提现限额以及 `base-sepolia:usdc`、`base-sepolia:eth` 两个报价资产。USDC 开关默认为关闭。通道接口返回 `baseUsdcPreviewEnabled`。App 通过 `POST /v1/user/withdrawals/base-usdc-preview` 提交 `recipient`、`totalUsd`，返回 `netUsdc`、`estimatedFeeEth`、`feeBudgetEth`、`estimatedDebitUsd`、`usdPerUsdc`、`usdPerEth`、行情来源和过期时间。Mini App 维持下载引导。

平台对 Base Sepolia 的 Circle USDC 合约模拟 `transfer(收款地址, 净额)`。收款资格沿用已验证的普通地址和委托钱包，支持当前 USDC 余额为零的地址。平台须同时持有足额 USDC 和支付网络费的 ETH。试算绑定同一区块，按实际 calldata 估算 Gas，验证转账返回成功，再计入 L2、L1 数据费和运营费。美元预算先扣除 ETH 费用上限的等值金额，再按 USDC/USD 换算净额并向下取到六位。成功时先按两项原单汇率合计已交付本金及授权内实耗，再将总额向下取到美分。普通失败仅计授权内实耗，平台原因用户扣款为零。[Circle 测试网 USDC 地址](https://developers.circle.com/stablecoins/usdc-contract-addresses) · [ERC-20 转账规范](https://eips.ethereum.org/EIPS/eip-20)

### 同一区块的两种收款钱包

2026-11-29 在 Base Sepolia 区块 65225076 做了两组只读验证。固定转 0.001 USDC 时，零余额地址比已有余额地址多估 17,549 Gas。随后分别以 $0.05 总上限重新试算，将各自的 ETH 预算扣除后得到下表中的不同净额。隔离测试价为 $0.98/USDC、$2,000/ETH，平台持有 0.053670 测试 USDC。对照地址仅用于模拟。[原始 RPC 与报价](../../backend/logic/chainassets/testdata/base-usdc-withdrawal-preview.json) · [测试网区块](https://sepolia.basescan.org/block/65225076)

| 收款前 USDC | 固定转 0.001 USDC 的预计 Gas | $0.05 上限下的 USDC 净额 | 预计网络费（wei） | 费用上限（wei） |
| --- | ---: | ---: | ---: | ---: |
| 19.946330 | 45,427 | 0.050027 | 253,964,043,031 | 486,514,285,055 |
| 0 | 62,976 | 0.049669 | 341,884,533,031 | 662,179,775,055 |

两笔试算的预计美元扣款均为 $0.04，未冻结或转账。同额历史实转可用于独立核对计费单位。5.3 的已确认转账通过合约 `Transfer` 事件核对到账 0.001 USDC，平台实际支付 270,282,000,167 wei，其中 L2 为 270,282,000,000 wei、L1 为 167 wei、运营费为零。这是 5.3 的历史回执，5.6 的独立出款记录见下文。[原始回执](../../backend/logic/chainreceipt/testdata/base-payout-usdc.json) · [历史测试网交易](https://sepolia.basescan.org/tx/0x6462633a1df60849426a7e531510a798509811ebcac6ea1ec0d634ebd84d3a2d)

在 backend 目录执行以下命令可复查两种收款地址，须保证平台持有足额测试 USDC 和 ETH。常规 HTTP 集成测试重放已保存的节点响应，涵盖资产库存不足、Gas 钱包余额不足、模拟返回 false、App 鉴权及只读保证。

```bash
DEXWALLET_TEST_BASE_USDC_WITHDRAWAL_PREVIEW=1 go test -count=1 -tags=integration -run '^TestLiveBaseUSDCWithdrawalPreview$' -v ./logic/chainassets
```

## 本人 USDC 提现与美元结算

数据库先升级到 business 58。在已有 local/dev Base 平台地址、Base 节点、两项独立汇率和美元限额的基础上，设置 `Withdrawal.EnableBaseUSDC: true` 和显式的 `Withdrawal.Risk` mock 策略。该开关同时提供 USDC 试算。Base ETH 或 Solana 的出款开关可各自配置。降级至 business 54 要求库中没有 Base USDC 提现单，旧版表约束会拒绝带有这些订单的降级。

App 读取 `baseUsdcEnabled` 后，向 `POST /v1/user/withdrawals/quote` 传入 `assetId=base-sepolia:usdc`、本人收款地址和美元总上限。报价单固定 USDC 净到账、两项美元汇率、预计 ETH 费用及 ETH 费用上限。确认时回传本单的 `failureFeeRule=a05_base_usdc_v1`，随后冻结美元并按风控结果进入审核或待执行。用户可在签名前撤回。Mini App 提供下载引导并可查看本人账单。

签名工具按原收款人、原 USDC 净额和当前规范区块重新模拟，验证平台的代币库存和 ETH 余额。先从原费用上限预留 L1 数据费及运营费，再确定本笔可负担的每 Gas 上限。两项汇率改变、收款钱包代码不再受支持或授权预算不足时，原单解冻，重新报价。节点暂时不可用或平台资金不足时保留原单。平台签署一笔向固定 USDC 合约调用 `transfer` 的交易，链、收款人、代币数量、nonce 和哈希绑定到原单。

```bash
go run ./tools/base_withdrawal_sepolia -f "$config" -asset base-sepolia:usdc -order "$idx" -action authorize -recipient "$recipient" -total-usd 0.05 -sponsor-key-file "$test_key_file"
go run ./tools/base_withdrawal_sepolia -f "$config" -order "$idx" -action step
```

成功结算须在最终区块核验原签名以及该合约唯一匹配的 `Transfer` 日志，核对付款人、收款人和六位精度的 USDC 数量并保存日志序号。平台核验实际 ETH 网络费，以原单 ETH/USD 汇率折算授权内实耗，再与按原 USDC/USD 汇率计价的本金相加。合计向下取到美分，扣款和退还由一张核销凭证原子完成。

最终失败须核对原交易的合约、calldata、回滚状态、空日志及实际网络费。先释放本金，只保留可扣的费用供判责。普通失败由用户承担授权内实耗，平台原因全额退还，费用不足一美分时全额解冻。未最终确认、回执缺失或证据矛盾时保留原单和冻结，继续追踪。App 及后台审核区分 USDC 本金与 ETH Gas，并链接到对应的 BaseScan 交易。

### 测试网 USDC 实转与原单核销

2026-11-29 深夜在隔离账本确认提现，2026-11-30 凌晨完成最终核销。测试用户初始美元余额为 $5.00，本单授权上限为 $0.05。使用固定测试价 $0.98/USDC 和 $2,000/ETH，锁定到账 0.049950 USDC，网络费上限为 524,152,373,977 wei。该次调整仅适用于隔离测试的单笔限额。

| 核对项 | 结果 |
| --- | --- |
| USDC 实际到账 | 规范区块 65229619，USDC 合约日志序号 1，转入 49,950 个最小单位。相邻两区块的 `balanceOf` 显示收款钱包从 19.946330 增至 19.996280 USDC，平台从 0.053670 减至 0.003720 USDC |
| 实际 ETH 网络费 | 45,047 Gas，L2 执行费 270,282,000,000 wei，L1 数据费 20,606,869,415 wei，运营费为零。合计 290,888,869,415 wei，按原单 ETH/USD 折合 $0.00058177773883 |
| 美元结算 | USDC 本金折合 $0.048951，与实耗合计 $0.04953277773883。向下取到美分后从原冻结扣 $0.04、退 $0.01，可用余额由确认后的 $4.95 变为 $4.96，冻结由 $0.05 归零 |
| 中断恢复 | 交易入块后终止首次测试进程，用同一状态文件、无签名密钥重启。最终确认前核销凭证为 0。最终确认后，重复执行原出款和结算，广播次数为 1，核销凭证为 1 |

[测试网交易](https://sepolia.basescan.org/tx/0x3ba4c11fd9bebd85543204fe7940adeca44d9821e28e261c56a1d9ba0ee725ae) · [公开回执、规范区块和余额记录](../../backend/logic/chainreceipt/testdata/base-usdc-withdrawal-sepolia.json)

复查原测试单时，在 backend 目录加载本机隔离 MySQL 测试配置，将 `DEXWALLET_TEST_BASE_USDC_WITHDRAWAL_STATE` 指向这次保留的 `.tools/base-usdc-withdrawal-55/run.json`，无需再提供签名密钥。另起一笔测试需要独立状态文件、足额的测试 USDC 与 ETH，以及 `DEXWALLET_TEST_BASE_WITHDRAWAL_KEY_FILE` 指向专用测试密钥。

```bash
go test -count=1 -tags=integration -timeout=29m -run '^TestBaseUSDCWithdrawalSepoliaRoundTrip$' -v ./tests/integration
```

失败判责使用独立 MySQL 账本和模拟的最终失败回执验证。冻结 $5.00 时，普通失败扣 $0.02、退 $4.98，平台原因退全部 $5.00。回执金额被改动、费用证据缺失或区块尚未最终确认时，冻结保留。并发处理同一回执及重复判责均只记账一次。


首次收取 USDC 时，服务在同一规范区块对完全相同的转账再次作只读模拟。对照模拟仅在状态覆盖中把收款人的 USDC 余额设为一个最小单位，并用 `balanceOf` 验证覆盖生效。两次模拟的执行 Gas 与运营费差额为正时，确认页显示折算后的额外美元，已包含在原网络费上限。原生 ETH 无需代币余额写入。试算节点须支持带状态覆盖的 `eth_call` 和 `eth_estimateGas`。[Base 节点 RPC](https://docs.base.org/base-chain/api-reference) · [接收规则](测试网美元链上转出.md#首次收款与美元支出上限)
