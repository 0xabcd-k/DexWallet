# Base Sepolia 平台 ETH 与 USDC 出款

5.3 第十三至十五批提供内部执行器 `chainsend.NewBase` 和显式测试工具 `backend/tools/base_payout_sepolia`。平台测试账户可向收款地址发送原生 ETH 或 Circle 测试 USDC，两种出款都由平台用 ETH 支付网络费。第十五批增加已签名交易的后台恢复。用户提现订单、账本结算与生产签名仍待接入。

## 授权与确认

1. 调用方给出稳定的请求键、收款地址、资产与精确金额、gas limit、每 gas 最高单价和优先费上限。金额和单价为十进制整数字符串。执行器核对 Base Sepolia 链 ID，从节点取得平台付款地址的 pending nonce，将授权字段和待签摘要一起保存。
2. 同一业务库中，ETH 和 USDC 共用同一组付款地址与 nonce 唯一约束。同键同参数可重复准备。更改原键对应的资产、目标、金额或费率会返回冲突。若另一个请求已占用当前 nonce，调用方须先处理该笔，待节点返回可用的新 nonce 后再准备下一笔。未签名的原单也保留占用。
3. 独立签名进程核对测试授权并签署 EIP-1559 类型 2 交易。两种消息都使用空访问列表。ETH 的目标是收款地址，calldata 为空。USDC 的目标是 Circle 测试合约，ETH value 为零，calldata 仅允许携带指定收款地址和代币数量的标准 transfer 调用。执行器使用 go-ethereum 解析签名交易，核对链 ID、签名摘要和恢复出的付款地址，在数据库保存完整签名交易和本地交易哈希后才允许广播。[EIP-1559 交易格式](https://eips.ethereum.org/EIPS/eip-1559)
4. 每次执行先按该哈希核对已存实收证据或向可信 RPC 取证。ETH 核对外层转账。USDC 同时核对原签名调用与最终回执中的 Transfer，要求 Circle 合约只发出一条 Transfer，付款人、收款人、数量与授权一致，并保存该日志在整个区块内的序号。两种资产都核对平台付款地址、实际网络费、交易位置、规范区块和成功回执。节点返回的签名交易字段也须能重算原哈希。达到 finalized 且实收事件写入后，出款单才标记为 confirmed。[Base 到账核验](Base到账核验.md) · [Base 最终性](https://docs.base.org/specifications/transactions/transaction-finality)

| 查询结果 | 原单的下一次处理 |
| --- | --- |
| 交易和回执均明确返回 null，pending nonce 与原交易相同 | 记录广播尝试并发送原始签名交易，核对返回哈希。节点曾接收后又丢弃交易时也适用。 |
| 已看到交易、尚无回执，或所在区块尚未 finalized | 保留原单，继续查同一哈希。 |
| 交易和回执均为空，pending nonce 已变化 | 返回 nonce 不一致。运维核对原哈希及该地址已用 nonce 的交易，保留原授权。 |
| RPC 断开、广播回执丢失或回执哈希异常 | 返回错误。再次执行时先查原哈希。 |
| 最终执行失败、签名或链上证据不匹配 | 返回对应错误，供调用方核查。 |
| 实收已保存，出款状态写回前进程退出 | 重启后从已存证据重新核验，复用同一到账事件。 |

`attempts` 是已登记的广播尝试数。ETH 实收事件记录外层 value；USDC 实收事件记录 Transfer 的 6 位精度本金。实际网络费由该交易的 L2 执行费、L1 数据费和 operator fee 相加。签名中的 fee cap 约束每单位 L2 执行 gas 的价格，本批保存的实际网络费供后续结算引用。[费用核验](Base到账核验.md)

## 隔离复验

从项目根目录加载本机专用测试配置。测试工具复用隔离库登记、迁移和清理机制。数据库要求 business 28。26 中的 ETH 出款单升级后保留原哈希和签名。有 USDC 意图时拒绝降至 26，有任一资产的意图时拒绝降至 25。

在本机私有工作目录保存独立的 policy JSON。字段为 `ChainID`（84532）、`Key`、`Sender`、`Recipient`、`WeiAmount`、`GasLimit`、`FeeCap`、`TipCap` 和签名进程独立核对的十进制字符串 `Nonce`。ETH 按 wei 填写本金，默认资产为 `base-sepolia:eth`。USDC 填 `AssetID` 为 `base-sepolia:usdc`、`WeiAmount` 为字符串 `"0"`，`TokenAtoms` 为正整数字符串，例如 `"1000"` 表示 0.001 USDC。测试合约为 `0x036CbD53842c5426634e7929541eC2318f3dCF7e`。复验前按测试账户当前 pending nonce 和对应交易的节点估算准备授权。测试密钥文件是只在本机读取的 JSON 私钥字符串。[Circle 测试网 USDC 地址](https://developers.circle.com/stablecoins/usdc-contract-addresses#testnet) · [ERC-20 转账和事件](https://eips.ethereum.org/EIPS/eip-20)

```bash
# work 指向本轮私有目录，testkey 指向 Base Sepolia 专用测试密钥
(cd backend && go build -o "$work/probe" ./tools/base_payout_sepolia)
probe() { "$work/probe" -state "$work/run.json" -policy "$work/policy.json" "$@"; }
probe -action prepare > "$work/prepared.json"
node scripts/payment_probe/base-payout-sign.mjs "$work/policy.json" "$work/prepared.json" "$testkey" "$work/signed.hex"
probe -action bind -signed-file "$work/signed.hex"
probe -action step
probe -action status
```

`work` 使用绝对路径。签名脚本通过锁定的 viem 重建交易并校验摘要，签名输出文件只创建一次。可指定 `-rpc` 选择可信 Base Sepolia 节点。等待最终性时，通过同一 run 和 key 再次执行 `step`。确认后用 `evidence` 导出原意图、费用和链上证据，`cleanup` 清理该次专用库。真实交易与隔离故障测试见[测试网实转与恢复验证记录](../design/工程工作记录/05-钱包与链上通道/5.3-平台链上收付基础/04验证记录.md)。

## 自动恢复与人工复查

在 local/dev 环境、dev 运行模式中，配置 `DEXWALLET_CHAIN_BASE_SEPOLIA_RPC_URL` 并在服务 YAML 加入平台付款地址，即可让后台接手该地址的 signed、submitted 出款。省略 `BaseRecovery` 时关闭扫描。调度进程只需公开地址。准备与签名仍由原有显式入口执行。

```yaml
BaseRecovery:
  Sender: "替换为本环境 Base Sepolia 平台付款地址"
```

默认使用 1 个 worker，空闲轮询间隔 5 秒，单次操作超时 30 秒、租约 60 秒、重试间隔 30 秒，最多领取 60 次。可通过 `Workers`、`PollInterval`、`OperationTimeout`、`LeaseDuration`、`RetryInterval`、`MaxAttempts` 配置。操作超时须在服务排空预算内，租约须长于操作超时。部署 business 28 前先暂停旧版 Base 出款进程和显式执行工具，完成迁移后再启动新版。

- 服务重启后先查原哈希。看到待打包交易或尚未最终确认的回执就延后再查。节点明确查不到交易及回执、pending nonce 仍匹配时，允许重播已保存的原字节，包括曾广播成功后又被节点丢弃的情形。
- 出现 nonce 分歧、签名或回执与原单冲突、链上执行失败，或耗尽检查次数时，调度进入 `review`。人工按原哈希和付款地址的 nonce 查明情况，再决定是否继续检查原单。应用层资金保持原状态。
- 租约到期后其他实例可接手，旧实例失去登记新广播的资格。查到最终实收时，一起写回出款确认、调度确认和 USDC 日志序号。实收已保存而写回中断时，重启可从本地证据完成确认。停机时先停止领取，再等待正在执行的查询和写入。

在 backend 目录使用运维工具。列表提供原交易哈希、nonce、资产和最小单位金额、广播次数、调度次数、最近错误和重试说明。重试记录操作系统用户及原因，恢复同一原单的检查预算。

```bash
go run ./tools/ton_recovery -network base-sepolia -f /本机配置/base.yaml -action list -state review
go run ./tools/ton_recovery -network base-sepolia -f /本机配置/base.yaml -action retry -key '<原请求键>' -reason '已核对原哈希与付款地址 nonce'
go run ./tools/ton_recovery -network base-sepolia -f /本机配置/base.yaml -action run-once
```

5.6 已在 Android App 接入[本人 Base ETH 提现](Base测试网美元提现试算.md)。用户确认的提现单与平台签名在数据库内绑定，恢复任务按原哈希核验并结算美元实耗。
