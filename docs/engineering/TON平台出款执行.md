# TON 平台出款执行

[项目入口](../README.md) · [5.3 方案](../design/工程工作记录/05-钱包与链上通道/5.3-平台链上收付基础/02实施方案.md) · [到账核验](TON到账核验.md)

## 当前交付范围

2026-11-19 已接通平台出款意图持久化、签名核验和单次广播执行入口，当前数据库 **business 22**。支持专用测试网 V4R2 平台钱包发送原生 TON 或固定 master 的测试 USDT（Jetton），签名接口与广播接口分别注入；普通检查使用确定性测试替身，真实测试网实转单独验收。

第七批完成 0.01 TON 实转，第八批完成 0.1 测试 USDT 实转和三段交易关联，详见下节。第九批已接通已签名原请求的持久恢复调度，生产签名服务和公开付款接口仍未接通。共享 `ServiceContext.TONSendIntents` 默认只组装存储；只有显式配置 TONRecovery 才启动扫描，允许恢复已签名的原消息，不自动签名或迁移。内置/外部用户钱包授权、主网及其他链出款仍按后续批次接入。

这不是提现业务单：不检查用户资格、报价、限额或占用，不修改美元余额、账本、订单或通知；Reconcile 仅保存经核验的链上实收事实。未来 5.6/6.8/6.9 调用前必须有自己的授权、资金占用和稳定业务身份；同一业务不能用新请求键绕开原意图。平台钱包签名与用户钱包签名责任保持分离。本批也不批准尚待审核的费用承担规则。

## 内部调用与可信边界

实现位于 `backend/logic/chainsend`，复用已有 tonutils-go 1.15.5，无新依赖。

- `NewStore(conn, tx)`：共享 SQL 客户端和事务执行器。`Find(ctx, key)` 返回意图、消息指纹、状态及诊断，不返回签名 BoC。
- `NewTON(store, Wallet, Signer, Broadcaster)`：固定网络 `ton-testnet` 和 V4R2 钱包。原生资产为 `ton-testnet:ton`；Jetton 必须额外配置可信 master，详见第八批。Wallet 含公钥、subwallet ID 和可选 JettonMaster；地址由固定版本合约与公钥派生，不接受任意平台出资地址。
- `Prepare(ctx, Proposal)`：内部请求键、收款地址、最小单位整数金额、seqno 和 validUntil 必须明确。规范化地址后固定全部付款事实；同键同参数返回原记录，异参拒绝。不同请求不能占同钱包的同一 seqno。
- `Execute(ctx, key)`：执行一次签名/提交或重放已保存消息。它不创建新意图，也不自动刷新 seqno、延长有效期、退款或重新付款。

平台钱包限定已经初始化、workchain 0 的 V4R2；seqno 必须大于 0，不附带 StateInit，不执行插件操作或任意合约 body。收款同样限 workchain 0，拒绝自身、零地址、非规范金额以及超出 TON Coins 120 位范围的数量。原生币发送一条空 body、non-bounce 消息；Jetton 发送固定格式的 transfer 消息。两者使用 mode 3（单独承担发送费并忽略可忽略的 action 错误）。因此钱包接收外部消息甚至消耗 seqno，仍不等于收款成功。

签名内容在调用 Signer **之前**固定：subwallet、有效期、seqno、操作、发送模式、收款目标及金额均进入 payload hash。Signer 只返回 Ed25519 签名，不能自行广播；执行器验证该签名确实对应固定 payload，再自行构造外部消息，保存完整 BoC、外部消息 cell hash 和 signed body hash。恢复时重新核对公钥策略、付款事实、签名、完整字节及两种哈希；不能只信任数据库状态标签。

生产 Signer 仍需在独立信任边界校验钱包及业务授权、额度和费用政策；当前接口不代表已部署密钥隔离。Broadcaster 限定受信任节点并核对测试网身份，不能接受用户提供任意 RPC。V4R2 签名本身不绑定网络，**测试网必须使用专用密钥**，不能复用主网出资密钥。普通检查使用内存临时密钥；显式真实探针仅使用本机不入库的专用测试网密钥，不使用生产密钥。

V4R2 消息编码依据锁定 SDK 的 `ton/wallet/v4r2.go`；防重放和有效期语义参见 [TON 钱包工作原理](https://docs.ton.org/contracts/standard/wallets/how-it-works)，钱包能力参见 [V4 文档](https://docs.ton.org/contracts/standard/wallets/v4)。本实现固定单次请求的时间和 seqno，不使用 SDK 每次读取当前时间/seqno 的常规构造流程。

## 状态与恢复规则

| 状态 | 已知事实 | 允许的下一步 |
| --- | --- | --- |
| `prepared` | 原意图已提交，尚无持久签名消息 | 对同一 payload 请求签名；拒签或签名应答丢失仍保留原意图 |
| `signed` | 完整签名消息已提交，可恢复原字节 | 有效期内保存广播标记，再调用外部通道 |
| `broadcast_unknown` | 已先保存广播尝试标记；可能尚未实际调用，也可能已上链 | 查询原事实；本入口仅允许有效期内重播完全相同的消息 |
| `submitted` | 广播适配器返回节点接收成功，结果已记录 | 查询链上执行和收款结果；重复 Execute 不再次广播 |

签名、节点请求都在短 SQL 事务之外，不注册到现有只允许同库副作用的后台任务处理器。顺序固定为：意图提交 → 外部签名 → 签名消息提交 → 广播未知标记提交 → 外部提交 → 节点接收结果提交。数据库事务持锁期间不进行网络 IO。

- 意图或签名消息提交应答丢失：只有重新读到完全一致的持久事实才继续；否则返回 `ErrOutcomeUnknown`，不能广播未证实落库的消息。
- 广播标记提交应答丢失：本次不调用外部通道；之后可用原键重新读取并执行。`attempts` 是已保存的尝试标记次数，可能包含标记后进程退出而未发送的情况，不是精确 RPC 次数。
- 广播超时/取消/错误、或节点接收后的数据库失败：保留原意图和消息。新执行器可重播同一 BoC，不能换 nonce 或有效期重新生成；节点拒绝也不能在这里自动解释为安全退款。
- 并发执行可能多次提交同一条消息，TON 钱包 seqno 防重放限制同一签名请求的执行。首个持久签名不能被后来者覆盖，迟到的错误不能把 `submitted` 改回未知。无需在数据库长时间持锁等待节点。
- 有效期已过：本地检查及广播标记事务的数据库时钟检查拒绝继续提交，返回 `ErrExpired`。`signed` 或 `broadcast_unknown` 原状态和消息仍保留；过期不证明之前没有付款，不退款、不释放 seqno、不另开替代付款。

节点接收不是执行成功，`MessageHash` 不是收款交易 hash。TON 索引器可能规范化外部消息，因此同时保留 signed body hash 作为后续关联材料。第七批已实现按签名 body 定位付款交易和单条原生币收款，最终业务结算仍未接通；不能把 `submitted` 用作产品“付款成功”。完整核验需要结合 [TON 到账核验](TON到账核验.md) 的收款事实并核对发送来源及原意图。

## 迁移与验证

SQL-first 源为 `backend/manifest/sql/ddl/chainsend/tables.sql` 和 `constraints.sql`；`000020_chain_send_intents` 新建独立表。生成 model 已登记生成器，事务锁定/更新保留在手写扩展。对 `(network, request_key)`、`(network, sender, seqno)` 分别唯一；状态、消息完整性、uint32 范围及次数由数据库约束保护。

升级不改历史到账事实或资金表。只要有意图历史，20 → 19 回退就会拒绝，避免丢失曾经授权的请求；回退失败会按迁移工具保留 dirty 状态和诊断，不应通过删记录或盲目 force 继续。部署前显式迁移，不在服务启动时执行。

普通检查在 `backend/` 执行：

```bash
go test -race ./logic/chainsend
go vet ./...
```

按 [隔离环境说明](开发与测试环境.md) 配好测试依赖后，独立运行：

```bash
go run ./tools/testenv run go test -race -tags=integration ./tests/integration \
  -run 'TestTONSend' -count=1 -timeout=120s
```

覆盖金额/目标/授权字段篡改、错误签名、持久消息损坏、12 并发同键、seqno 冲突、各提交边界应答丢失、超时后新实例恢复、迟到失败、签名后过期及资金表不变。签名使用真实密码学计算，广播与时钟故障为确定性测试替身；这不计为真实钱包、节点或链上付款验收。实际结果见 [5.3 验证记录](../design/工程工作记录/05-钱包与链上通道/5.3-平台链上收付基础/04验证记录.md)。


## 第七批：真实测试网发送与实收关联

2026-11-19 已通过新发送执行器完成 **0.01 TON** 实转，平台出资为专用测试网 V4R2 钱包；收款是此前专用测试 W5 平台钱包。数据库保持 business 20，没有新 API、迁移或美元余额写入。此前第六批的模拟结论与本批真实证据分别保留。

`ProcessSigner` 直接调用配置的可执行文件，不经 shell。业务进程通过 stdin 传递公共付款事实，子进程读取独立的测试 seed 文件和预先固定的单意图 policy，重建目标、金额、seqno、有效期、网络和 payload hash，只返回签名。测试签名器拒绝 policy 外的请求与超过 15 分钟的授权窗口；测试 seed 必须是仅所有者可访问的小型文件。执行器仍独立核对返回的签名。本机同一操作系统用户的两个进程只验证接口隔离，**不等于生产密钥权限隔离/HSM 已部署**；生产需独立身份/权限与业务授权政策。

`chainassets.SubmitTON` 只接受测试网，先核对节点 zero-state，再提交已持久化的 BoC；节点回执 hash 必须等于本地外部消息 cell hash。HTTP 错误、ok=false、哈希不符或超时都不能视作安全未付款，不自动重签/重发。沿用固定节点配置、超时和响应大小约束，公开无 key 请求间隔 1.1 秒。接口依据 [TON Center 发送接口](https://docs.ton.org/api/v2/send/send-boc-return-hash)。

`TON.Reconcile(ctx, key, receipts)` 先重新验证原意图及持久签名，再通过 [transactionsByMessage](https://docs.ton.org/api/v3/blockchain-data/get-transactions-by-message) 的 body_hash 定位付款交易，用 adjacentTransactions 的 out 方向取得收款交易。它不接受用户提交的“付款成功 tx”，也不凭金额相同借用另一笔交易。

- 必须只有一笔候选发送交易及一条对应原生币消息；发送账户、外部 signed body hash、无 StateInit、目标、金额、空 body、non-bounce 均须符合原意图。发送钱包计算/action 成功，收款按既有 TON 事实规则核验。
- 复用 TON 到账核验的 finalized、非模拟、主链/分片块、消息 hash/完整内容、LT 顺序、数量与目标校验。此为可信节点/索引器证据核验，仍不是本地轻客户端共识证明。
- 查不到/未最终确认保持未确认，失败或错误证据明确报错；不退款、不重新付款。Reconcile 不受原签名到期限制，因为到期不能否定此前付款。
- 实收事实先提交，再将发送记录至少推进到 submitted。两次短事务之间宕机可用原意图重查并复用同一事件；不会丢实收、重复记账或重新广播。submitted 仍只表达已被接收，查询结果另返回经核验的实收、付款交易及内部消息身份，不借此新增“用户提现成功”业务状态。

### 显式探针与恢复

已有 Node 探针依赖安装于 `scripts/payment_probe/`；本批未新增依赖。`scripts/payment_probe/ton-send-setup.mjs` 的 key/inspect/fund/initialize/policy 分别创建专用测试密钥、只读检查、转入 0.1 测试 TON、独立初始化 V4R2（转回 0.001 TON）、保存 0.01 TON 测试意图。fund/initialize 在发送前独占创建本地记录与 BoC；已有记录时拒绝另建，未知结果先查原交易，不能删除文件来重跑。seqno 0 初始化仅为测试准备，不纳入正式发送器支持范围；准备及主测试的数量和费用分开记录。

主探针位于 `backend/tools/ton_send_testnet`，只使用 `testenv` 验证过的本机专用数据库账号，第一次 prepare 创建独立数据库和资源登记，保留在 `--state` 文件。后续进程加载同一数据库与意图；失败不自动删除数据库或改变付款键。

在 `backend/` 构建：

```bash
go build -o ../.tools/ton-live-send/ton_test_signer ./tools/ton_test_signer
go build -o ../.tools/ton-live-send/ton_send_testnet ./tools/ton_send_testnet
```

在仓库根加载 [本机隔离配置](开发与测试环境.md) 后，命令形态如下（路径须指向本次专用测试配置）：

```bash
.tools/ton-live-send/ton_send_testnet --action prepare --state .tools/ton-live-send/run.json --policy .tools/ton-live-send/policy.json
.tools/ton-live-send/ton_send_testnet --action execute --state .tools/ton-live-send/run.json --policy .tools/ton-live-send/policy.json --signer /绝对路径/ton_test_signer --seed-file .tools/ton-live-send/v4-test.seed
.tools/ton-live-send/ton_send_testnet --action reconcile --state .tools/ton-live-send/run.json --policy .tools/ton-live-send/policy.json --evidence .tools/ton-live-send/confirmed-evidence.json
```

status 只查库。cleanup 必须重新核验成功且通过 `--evidence` 保存公共实收证据后才清理登记的数据库；未知结果不得使用通用清理命令删除发送记录。清理会输出资源诊断及结果 JSON，state 文件保留，不能将已清理的运行误当成新付款。普通检查不联网；真实探针必须显式调用，账户余额、节点不满足时保留诊断。

本次重复 execute 故意配置不存在的签名器和不可达 RPC，仍返回同一结果、attempts=1；再次 Reconcile 复用原实收事件，随后数据库已清理。公开证明与验证结果见 [第七批记录](../design/工程工作记录/05-钱包与链上通道/5.3-平台链上收付基础/04验证记录.md)，真实快照进入单元回归。第八批的 Jetton 出款、第九批的持久恢复调度见下节；业务接入、用户提现和费用扣取仍未开放。


## 第八批：测试 USDT / Jetton 平台出款

沿用同一发送状态与恢复路径，不新增第二套发送任务。`Proposal.Jetton` 全零时保持原生币历史编码；非空时必须完整提供 master、发送方代币钱包、attachTon、forwardTon 和 queryId。`Atoms` 表示代币最小单位数量，`Recipient` 是最终收款 owner，不能填成代币钱包。

| 固定事实 | 规则 |
| --- | --- |
| master / 资产 | 与可信 Wallet.JettonMaster 一致；本发送器的测试资产 ID 为 `ton-testnet:usdt:<规范 raw master>`，节点配置也使用同一 raw master；收款服务按资产 ID 与 master 同时匹配 |
| 发送代币钱包 | Prepare 和未提交的 Execute 通过已配置 master 的 get_wallet_address 派生平台 owner 地址，必须与固定钱包一致；网络 IO 在 SQL 事务外 |
| attachTon | 正的 nanoton 整数，单独的合约执行预算，不是 USDT 本金或实际费用；发送 action 费用另由 V4 钱包承担 |
| forwardTon | 非负且小于 attachTon；本次测试为 1 nanoton，用于通知 |
| queryId | 明确且固定的非零 uint64，不使用 SDK 随机默认值；不是订单幂等键，也不替代钱包 seqno |
| 余款 / 附加操作 | response_destination 固定为出资 V4 owner；不接受 custom_payload、非空 forward_payload、额外转账或任意合约调用 |

transfer 采用 [TEP-74](https://github.com/ton-blockchain/TEPs/blob/master/text/0074-jettons-standard.md) 与已有 tonutils-go TL-B 类型编码，发送到代币钱包的内部消息为 bounce=true、mode=3。独立测试签名器同时核对原始单意图 policy、资产、主币预算与精确 payload；不能用另一份预算重新签名来恢复原付款。机制依据 [TON Jetton transfer 说明](https://docs.ton.org/contracts/standard/tokens/jettons/transfer)。

`ReadTONJettonSendEvidence` 按原 signed body hash 查 V4 发出指令的交易，再沿两次出站消息查询取得发送方代币钱包和收款方代币钱包交易；同时读取 master 对两个 owner 的当前派生结果。`RecordJettonSent` 校验三段身份、完整消息对应、LT/主链顺序、执行状态、数量、query_id、TON 预算、余款目标与空 payload，然后复用原有收款事实持久化和事件去重。源钱包、代币钱包或收款环节尚无记录时保持未确认，不把节点接收当成到账。

收款方代币钱包成功处理 internal_transfer 才表示代币到账；后续 transfer_notification 的 no_gas 不推翻已发生的代币入账。当前 master 映射和可信索引器响应仍不是历史合约状态或轻客户端共识证明。`TONSentStored.SenderHash` 是 V4 发出指令的交易，`MessageHash` 是最终进入收款代币钱包的 internal_transfer 消息；数据库内已有外部消息 hash/body hash 不改变。

### 数据库与重复执行

business 21 增加 `chain_send_intent.jetton_json`，存储规范 JSON；旧原生意图为空字符串，无需改写。JSON 与原始付款事实共同参与幂等比较，恢复时重新构建并核对 payload 与签名 BoC。21 → 20 只允许无 Jetton 历史时执行；存在任何 Jetton 意图都拒绝回退，原生历史可完整往返迁移。回退失败保留 dirty 状态，不能删意图来解除限制。20 → 19 原有保护继续保留。

`Reconcile` 在签名过期后仍可查询原付款，先提交实收，再推进发送标记；中间提交失败可恢复同一事件。已 submitted 的 Execute 直接返回原事实，不访问派生 RPC、签名器或广播接口。

### 测试准备和证据

`scripts/payment_probe/ton-jetton-send-setup.mjs` 固定测试网、已有测试 master 与专用钱包，提供 inspect / fund / policy / report。fund 仅为本次测试从已有 W5 转入 0.1 测试 USDT，提交前以独占文件保存记录和 BoC；policy 固定 Go 执行器转回的单一付款，report 读取已确认的链上公开证据和两条后续通知/余款交易。重复运行不能删除原记录或改 key 绕开未知付款。主流程复用 `ton_send_testnet`，工作目录 `.tools/ton-jetton-send/`，不增加线上 API、自动任务或测试依赖。

本次是社区测试代币，不是主网官方 USDT；测试 master 与代码 hash、全部三段交易、余款和费用已保存于 [第八批验证记录](../design/工程工作记录/05-钱包与链上通道/5.3-平台链上收付基础/04验证记录.md)。0.05 TON 仅为本次预留预算；完整路径观察成本为 2,771,965 nanoton，收款事实表的 FeeAtoms 只记录收款代币钱包交易的 849,141 nanoton。两者不能混用，也没有扣取用户费用。生产预算估计、费用政策、独立签名权限、持久扫描和业务结算仍待接入。


## 第九批：持久扫描与原请求恢复

7.3 的 [TON 多付退款按原签名自动核验](../design/工程工作记录/07-运营后台/7.3-异常订单处理/03实施记录.md#ton-多付退款按原签名自动核验)支持原生 TON 和项目测试 USDT。`ton-surplus:` 请求按平台账户和签名有效窗口定位原交易。已有提交标记时只核验，不重复广播。查不到、轨迹未完成或证据矛盾均保留原单，按原调度策略继续核验或转人工。

当前数据库 business 22。新增 `chainsend.Recovery` 与 `RecoveryRuntime`，只扫描固定测试钱包下已持久签名的 signed / broadcast_unknown / submitted 请求；prepared 不自动处理。运行时不持有 Signer，`NewTON` 允许只读/恢复执行器不配置签名器，此时显式 Execute 未签名请求返回 ErrSigningUnavailable。它不会创建新付款、续签、换 seqno 或延长有效期。

调度规则以原消息为单位：

1. 先用原 signed body hash 核验发送与收款事实。核验通过时复用已有事件去重，保存实收，再推进发送状态及调度确认标记。
2. 原请求尚未确认、仍在有效期内，且发送状态为 signed / broadcast_unknown 时，通常最多执行一次原 BoC 恢复。`ton-surplus:` 有提交标记后禁止重播。submitted 只查询，不再次广播。RPC 错误或异常证据也不触发广播。
3. 原签名过期后继续只读核验。查询次数用尽、签名/证据不符或链上执行失败时转为 review，保留原消息和原因；review 不是付款失败、退款许可或资金释放。
4. 运营核实问题后可按原请求 key 恢复一轮有上限的核验。重试不修改任何签名事实、数量、目标、预算、有效期或 nonce，旧租约代次继续失效。

### 调度状态和并发

新增字段放在原 `chain_send_intent` 行内，避免签名已提交却丢失入队动作；旧 signed 记录在显式启用后同样可发现。原 `state` 仍表示发送进度，独立的 recovery_state 表示调度进度：

| 调度状态 | 含义 |
| --- | --- |
| ready | 已签名请求等待到期检查；未签名行也使用默认值，但不参与扫描 |
| running | 领取已提交，外部核验/原消息恢复进行中 |
| confirmed | 已核验并保存原收款交易 hash；不是用户订单或账本结算完成 |
| review | 证据异常或自动检查次数用尽，停止自动处理，等待核查 |

同钱包副本使用相同公钥、subwallet、代币白名单和恢复策略。数据库 READ COMMITTED 短事务、分别索引的到期/过期查询和 FOR UPDATE SKIP LOCKED 完成领取；时间使用数据库 UTC，generation 每次领取递增。RPC、广播和长等待不在领取事务内。结果只能由仍持有效租约的同代次写回；进程退出、超时或领取提交应答丢失由过期租约重新领取。

租约不能撤回已经发出的网络请求。极端停顿下，两个实例可能观察或提交同一 BoC；资金保护仍由原消息不可变、钱包 seqno 防重放及收款事件去重共同承担。旧实例不能覆盖新实例的调度结果。实收提交后、调度回写前失败，可在下次领取复用同一实收；发送状态更新只修改 state/attempts/last_error，不反复写出签名 BoC。

recovery_attempts 是领取次数，包含领取后未完成就退出的情况；与原 attempts（广播标记次数）分开。默认最多 60 次，每次未完成后间隔 30 秒，不是新的产品订单有效期或退款等待时限。没有新增消息队列、通用任务框架或链上费用规则。

### 显式配置与生命周期

仅 Environment=local/dev 且 Mode=dev 允许启用，网络固定 ton-testnet；不配置 TONRecovery 时完全不启动。使用专用测试钱包公钥，不复用主网钱包。配置示意如下，公钥须替换为既有已签名请求所属的专用钱包公钥；仅使用原生 TON 时可省略 JettonMaster。

```yaml
ChainAssets:
  Timeout: 30s
  Networks:
    - Network: ton-testnet
      URL: https://testnet.toncenter.com
      TestUSDTContract: 0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e
TONRecovery:
  PublicKey: '<专用测试钱包的 base64 公钥>'
  SubwalletID: 698983191
  JettonMaster: 0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e
  Workers: 1
  PollInterval: 5s
  OperationTimeout: 30s
  LeaseDuration: 60s
  RetryInterval: 30s
  MaxAttempts: 60
```

Workers 允许 1–8；租约须大于单次操作期限，操作期限不得超过 ShutdownTimeout。原生币和 Jetton 混用同钱包时，JettonMaster 必须与节点资产配置的规范 raw master 一致；缺少或错误的白名单会使不匹配的原请求进入 review，不能依靠换配置自动重新归属。沿用 ChainAssets 的 Redis/API 配额配置要求；无 API key 的公共节点只适合低并发验证。TON 恢复不依赖 RocketMQ 开关。

与 API 共用进程和依赖，通过 ServiceContext.StartBackground 显式启动；主模板和实际 main 同步调用 StopBackground / WaitBackground。停机先停止两个后台池的新领取，再等待既有工作，最后关闭链节点客户端和数据库。排空超时取消操作并报告错误，依赖保留到进程结束，未完成租约留待下一实例；不伪造完成标记。启动缺少迁移会明确失败，不自动建表。

### 运维与迁移

`backend/tools/ton_recovery` 默认只列出固定钱包的已签名记录，显示原目标/资产/金额/body hash、发送与调度状态、次数/代次、到期与租约时间、实收 hash 及错误；不输出 BoC。加载显式配置后，从 backend 执行：

```bash
go run ./tools/ton_recovery -f /本机配置/ton-recovery.yaml -action list -state review
go run ./tools/ton_recovery -f /本机配置/ton-recovery.yaml -action retry -key '<原请求key>' -reason '核实节点恢复，继续检查原消息'
go run ./tools/ton_recovery -f /本机配置/ton-recovery.yaml -action run-once
```

retry 仅接受 review，保留最后一次 OS 操作者和原因，重置本轮领取次数并增加 generation；不重置发送状态或已存在的链上事实，不提供强制成功/失败入口。run-once 显式执行一项到期工作，未确认或失败会返回非零并保留诊断，不能把命令退出码当成付款失败。工具不启动 API 或后台循环，也不持有签名能力。

business 22 新增调度字段、两个索引与状态/租约/计数/确认 hash 约束。空库和未签名、未调度的 prepared 历史可回退；存在已签名请求或恢复历史时拒绝 22 → 21，避免丢失待恢复付款或核验结果。迁移失败按既有流程保留 dirty 与诊断，不删除付款来解除保护。

本批已通过真实隔离数据库的并发、租约、故障和停机验证，并对之前已消费且过期的 TON / USDT 历史消息完成真实节点只读恢复。未读取私钥、未新增链上交易；证据见 [第九批验证记录](../design/工程工作记录/05-钱包与链上通道/5.3-平台链上收付基础/04验证记录.md)。生产签名隔离、prepared 请求的业务授权调度、充值归属/订单入账、其他链出款及正式用户开放仍待实施。

## A05 本人提原生 TON 的到账与费用

2026-11-30，项目在 TON Testnet 用同一已部署 V4R2 平台钱包向两个自控地址分三次发送，每笔 0.01 TON。第一笔发往已部署的 W5，第二笔发往由本机专用测试密钥派生、此前没有交易或余额的 W5 地址。第三笔发给第二笔的同一地址，其间该钱包保持未部署。三笔都没有附带 StateInit，采用现有原生出款执行器的空消息体、non-bounce 和 mode 3。本批验证出款通道与费用口径，美元提现报价和结算仍待接入。[完整交易证据与原签名消息哈希](../../backend/logic/chainreceipt/testdata/ton-native-withdrawal-cost.json)

| 测试网实测，单位 TON | 已部署 W5 | 新钱包首次收款 | 同一钱包再次收款，仍未部署 |
| --- | ---: | ---: | ---: |
| 内部消息金额 | 0.010000000 | 0.010000000 | 0.010000000 |
| 收款钱包余额实际增加 | **0.009961093** | **0.010000000** | **0.009999999** |
| 收款端本次费用 | 0.000038907 | 0 | 0.000000001 |
| 平台实际费用（平台余额减少额减去消息金额） | 0.000421875 | 0.000387736 | 0.000387747 |
| 其中平台钱包本次收取的存储费 | 0.000034140 | 0.000000001 | 0.000000012 |
| 平台实际费用扣除平台钱包存储费 | 0.000387735 | 0.000387735 | 0.000387735 |
| 收款前后状态 | active → active | nonexist → uninit | uninit → uninit |
| 最终收款交易所在主链高度 | 101275063 | 101275113 | 101275745 |

已部署 W5 收款时支付 36,401 nanoton 执行费和 2,506 nanoton 存储费，合计 38,907 nanoton。首次收款地址的计算阶段报告 `aborted / no_state`，该笔无退回消息，入账阶段（credit_ph）记入 10,000,000 nanoton，交易后余额也是 10,000,000 nanoton。钱包保持未部署，持有人之后使用资金时仍需部署钱包。第三笔实际扣了 1 nanoton 存储费，余额从 10,000,000 增至 19,999,999 nanoton。[已部署钱包的收款交易](https://testnet.tonviewer.com/transaction/5890b8ec2711b7f82f4a8ea873782946b903737ad8e0f5530365ec586dab34d8) · [首次收款交易](https://testnet.tonviewer.com/transaction/a61e565ca3fb4623635900fcb033d8538161b9e64cec8fa8f8b462880483b318) · [同一钱包第二次收款](https://testnet.tonviewer.com/transaction/22f002d374f2f78a56bdd7e7cc7d6ac9195d9a16b59cf8718945f8fd9caa5554) · [TON 钱包与余额](https://docs.ton.org/standard/wallets/how-it-works)

平台侧用付款交易自身的余额前后值核对实耗。第一笔平台减少 10,421,875 nanoton，扣除本金后为 421,875，恰等于付款交易的 `total_fees` 377,429 加出站消息剩余转发费 44,446。第二笔同样有 343,290 + 44,446 = 387,736。第三笔为 343,301 + 44,446 = 387,747。三笔的平台费用差额来自平台钱包自身累积的存储费。收款端余额增量单独用收款交易的前后状态核对。三笔各广播一次，以原签名消息体哈希重复对账均复用原收款事件。上述数值为已完成交易的实耗，未来报价应随链费和钱包状态试算。[已部署场景的付款交易](https://testnet.tonviewer.com/transaction/fa442a73a57c689c070a02146d3b9bad4f83e98d4632b3805ea3cf621dc1a119) · [首次收款场景的付款交易](https://testnet.tonviewer.com/transaction/062486a7296251b383aa8187f2cda029f2704b6396c061f6752755e531ac9906) · [费用逐项审核](../design/链上资金费用逐项审核.md)

在 `backend/` 运行以下检查。第一条重放已保存的三份证据，第二条从测试网重查原交易。两条都只读取交易，不需要私钥。

```bash
go test ./logic/chainreceipt -run '^TestTONNativeWithdrawalCosts$' -count=1 -v
DEXWALLET_TEST_TON_RECEIPTS_LIVE=1 go test -tags integration ./logic/chainreceipt -run '^TestLiveTONNativeWithdrawalCosts$' -count=1 -v
```

## App 本人原生 TON 提现试算

Android App 在美元余额的提现页选择 TON 测试网，输入收款地址和美元总支出上限。已部署的普通 V4R2 和默认 Testnet W5R1 钱包按合约代码、钱包数据、公钥和地址核对。未部署的地址需提供 32 字节的十六进制钱包公钥，App 与服务端各自派生默认 V4R2 和 Testnet W5R1 地址并核对。内置钱包的地址列表提供测试网公钥，旧钱包可点「查看 TON 公钥」完成本机解锁并补齐公钥。收款后首次支出时须部署钱包。四项 A05 决议已通过逐项审核。[费用审核表](../design/链上资金费用逐项审核.md)

App 身份通过 `GET /v1/user/withdrawal-channel` 读取 `tonPreviewEnabled`，再调用 `POST /v1/user/withdrawals/ton-preview`。请求传入 `recipient`、`totalUsd`，未部署钱包附带 `publicKey`。响应含 `sentTon`、`estimatedGainTon`、`recipientFeeTon`、`platformFeeTon`、`feeBudgetTon`、`estimatedDebitUsd`、原汇率、来源、钱包状态及过期时间。该接口只读，Mini App 身份调用返回 403。本批交付到试算，订单确认、冻结、广播及美元结算在后续批次接入。已用已登录 App 身份访问该接口，对比前后提现单及冻结记录数相同。

本地开发服务须配置 TON Testnet 节点、Redis 查询限速、`ton-testnet:ton` 的有效美元报价和提现限额。设置 `Withdrawal.TONPreview.Treasury` 为已部署的 V4R2 平台钱包，`TonAPIURL` 为提供模拟的测试网 TonAPI，`FeeBudgetNano` 为每次发送的平台费用上限（整数 nanoton）。省略 `TONPreview` 即关闭该通道。公共 TonAPI 在连续试算时曾返回 HTTP 429，此时接口返回暂不可用，可稍后重新试算。本次使用 `ChainAssets.Timeout: 25s`。TON/USD 复用现有有效行情来源，支持新鲜 Kraken 行情和显式的本地测试价表。[行情配置](测试网充值报价.md)

平台发送量按「美元上限 ÷ TON/USD」向下取整至 nanoton，再减去费用上限。服务端检查测试网区块头，以当前平台钱包 seqno 模拟与原生出款执行器同格式的 non-bounce 消息。模拟须核对原外部消息、唯一的内部付款消息及收款交易实际记入的金额。收款钱包预计净增等于发送量减去收款端费用。平台本次可计费金额等于平台交易总费用加出站消息剩余转发费，再减平台钱包自身存储费。预计美元扣款只折算发送量和可计费金额，合计向下取到美分。模拟缺失、平台余额不足或估算超出授权预算时须重新询价。

2026-11-30 的只读在线验证采用隔离测试价 **$10/TON**、美元上限 **$0.11**、平台费用上限 **0.001 TON**。这些是复验参数。模拟值会随钱包状态和区块费用变化。[三份模拟交易原文与钱包状态](../../backend/logic/chainassets/testdata/ton-withdrawal-emulation.json)

| 收款钱包状态 | 平台发送 TON | 预计钱包净增 TON | 收款端费用 TON | 可计费的平台费用 TON | 预计美元扣款 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 已部署 | 0.01 | 0.009963532 | 0.000036468 | 0.000387735 | $0.10 |
| 已收过款，仍未部署 | 0.01 | 0.009999997 | 0.000000003 | 0.000387735 | $0.10 |
| 全新派生地址 | 0.01 | 0.01 | 0 | 0.000387735 | $0.10 |

在 `backend/` 运行以下命令可离线重放或重新在线试算。在线验证使用公开地址和无效签名做模拟。

```bash
go test ./logic/chainassets -run '^TestTONWithdrawalPreview$' -count=1
DEXWALLET_TEST_TON_WITHDRAWAL_PREVIEW=1 go test -tags integration ./logic/chainassets -run '^TestLiveTONWithdrawalPreview$' -count=1 -v
```

## 原生 TON 出款的最终费用核验

后台恢复确认收款后，可以用原出款请求和已归档的收款回执复算这笔原生 TON 的实耗。执行器验证平台原签名、收发地址、发送数量和内部付款消息，再读取两笔最终交易各自的交易前后余额。收款交易哈希仅用于定位记录。相同地址和相同数量的另一笔付款不能用于本单。[TON 交易和费用字段](https://docs.ton.org/foundations/messages/overview)

| 返回字段（整数 nanoton） | 含义 |
| --- | --- |
| `sentNano` | 平台发送的本金 |
| `platformFeeNano` | 平台余额减少量扣除本金，须等于付款交易总费加出站消息剩余转发费 |
| `platformStorageNano` | 本次在平台钱包收取的存储费，由平台承担 |
| `chargeablePlatformFeeNano` | 平台总费减平台存储费，美元结算时还需应用用户在原单授权的费用上限 |
| `recipientFeeNano`、`recipientGainNano` | 收款钱包自行支付的费用与实际余额增量，两者之和须等于发送本金 |

在 `backend/` 下使用仍保留的隔离出款数据库和原公开策略。后台已确认的出款可直接执行下列命令。手动运行 `reconcile` 的出款需补传 `-recipient-tx`，值取其 `delivery.receipt.transaction.signature`。命令仅查本地数据库，须在 `cleanup` 前执行。

```bash
go run ./tools/ton_send_testnet -action withdrawal-cost -state "$STATE" -policy "$POLICY"
```

三笔测试网出款（已部署、首次收款、未部署钱包再次收款）的可归属费用均为 387,735 nanoton。首次收款这笔的收款端费用为零。缺少两端交易余额、平台存储费或最终到账证明时，核验返回错误。该批验证成功回执。后续的报价和确认冻结见下节。[三笔原始交易证据](../../backend/logic/chainreceipt/testdata/ton-native-withdrawal-cost.json)

## App 原生 TON 提现原单与美元冻结

Business 59 支持在本地开发环境为 TON Testnet 原生 TON 建单。保留既有 `Withdrawal.TONPreview` 配置，仅在启用订单测试时设置 `Withdrawal.EnableTON: true`，并配置显式 mock 风控、美元限额和有效的 TON/USD 行情。通道接口的 `tonPreviewEnabled` 表示可试算，`tonEnabled` 表示可建单确认。通过审核或风控放行后可按原单发起测试网出款。

1. App 向 `POST /v1/user/withdrawals/quote` 提交 `assetId=ton-testnet:ton`、`recipient`、`totalUsd`。未部署钱包还须提交与地址匹配的 `publicKey`。服务端按原生 TON 消息模拟出款，保存规范化地址、钱包状态、已验证的公钥、发送量、两端预计费用、费用预算、汇率来源和版本。报价时美元仍可使用。
2. 回执的 `netQuantity` 在此通道表示平台发送量。App 单列 `estimatedGainTon`（预计收款钱包净增）、`estimatedRecipientFeeTon`（收款钱包自付）和 `estimatedFeeQuantity`（可计费的平台发送费用）。美元预算覆盖发送本金和平台费用上限。新钱包没有额外收费时，确认页只说明之后转出时需要部署。
3. 用户确认原单时调用 `POST /v1/user/withdrawals/{idx}/confirm`，回传 `failureFeeRule=a05_ton_native_v1`。按 `totalUsd` 一次性冻结美元。余额不足时返回 `INSUFFICIENT_BALANCE`，报价仍可在有效期内确认。报价过期须重新询价。风控通过后为 `ready`，需人工审核时为 `pending_review`。
4. 签名前可调用原单的 `cancel` 全额释放美元。通道关闭后仍可撤销已冻结的订单。Mini App 可查询本人订单，建单、确认和撤销入口仅对 App 开放。

开发验证使用隔离 MySQL 和新派生的 W5 地址。用 0.11 测试美元授权，在当时 $10/TON 的测试汇率下，平台拟发送 0.01 TON，预计接收端费用为零，预计平台费用 387,735 nanoton，上限 1,000,000 nanoton。账户只有 $0.10 时确认被拒绝，补足 $0.01 后两次并发确认只建立一笔 $0.11 冻结。关闭通道后重复撤销，可用金额恢复至 $0.11，链上出款意图为零。[验证记录](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md)

从已配置隔离 MySQL 的开发环境进入 `backend/` 可复验。默认使用确定性模拟；以下命令启用 Testnet 在线模拟和本地测试账本。

```bash
DEXWALLET_TEST_TON_WITHDRAWAL_ORDER=1 go run ./tools/testenv run go test -tags=integration ./tests/integration -run '^TestTONWithdrawalOrderFunds$' -count=1 -v
```

## App 原生 TON 提现出款与成功结算

Business 60 将每笔已冻结的美元原单与一条 V4R2 平台签名关联。local/dev 环境启用 `Withdrawal.EnableTON`，`TONRecovery` 配置对应平台钱包的测试网公钥与 subwallet。平台测试私钥仅由单次授权命令读取。审批、换绑限制、付款条件和账户状态在签名前复核。签名复用刚模拟过的发送量、收款人、seqno 和有效期。汇率、来源、发送量改变或平台费用超过预算时，需重新报价并释放原冻结。

在 `backend/` 下使用指向隔离测试库的配置。授权参数中的地址使用原单的规范地址，美元总额保留两位小数。

```bash
go run ./tools/ton_withdrawal_testnet -f "$WITHDRAWAL_CONFIG" -action authorize -order "$ORDER_IDX" -recipient "$RECIPIENT_RAW" -total-usd 0.11 -sponsor-key-file "$TON_TEST_SEED_FILE"
go run ./tools/ton_withdrawal_testnet -f "$WITHDRAWAL_CONFIG" -action step -order "$ORDER_IDX"
```

授权事务同时写入签名和订单关联。后台恢复或手动 `step` 先查原签名，再按需广播同一条有效消息。节点限流、广播结果未知或缺少最终证据时，美元继续冻结。发送窗口关闭后仍可追踪原消息。重复授权可查回原签名。`step` 返回待确认时，可稍后用相同订单再查。

核销使用最终发送与收款两笔交易的归档证据。可扣平台费用为该笔发送成本扣除平台历史存储费用，封顶于原单授权。发送本金和可扣费用按原单 TON/USD 汇率折算，总扣款向下取到美分。未用美元与本金核销同事务入账。收款钱包自付费用体现在链上余额变动。App 订单展示实际净增、实际收款费用、美元实扣和退回金额；收款交易哈希链接到测试网浏览器。

已签名订单的资金与交易关联受迁移保护。原生 TON 的失败证据与退款规则见下节。实际金额及恢复记录见[验证记录](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md#business-60-原生-ton-提现出款与成功结算)。

## 原生 TON 提现失败结算

Business 61 支持本地 App 的 A05 原生 TON 提现。V4R2 平台钱包使用 mode 3 发送一条付款消息，钱包可以接受外部签名、递增 seqno，同时跳过内部付款动作。核验以平台原签名为起点，同时校验网络、最终分片块与主链高度、平台钱包代码、收款地址、固定金额、付款有效期及签名前后的钱包状态。只有唯一付款动作被跳过、生成消息数为零、钱包 seqno 已从原值递增一且余额差与网络费用完全相符，才可按这条路径释放美元。[TON 官方钱包规范](https://docs.ton.org/contracts/standard/wallets/v4) · [TON 发送模式](https://docs.ton.org/languages/func/stdlib)

| 链上证据 | 原单和美元处理 |
| --- | --- |
| 平台交易已最终确认，付款动作跳过，支付本次费用后平台钱包的余额不足以发出本金 | 自动判为平台原因，一次性退回全部冻结美元，平台承担全部费用 |
| 付款动作跳过且证据完整，原因仍需审核 | 先释放本金与未用预算。仅保留已授权、可归属且向下取到美分的费用。可扣额为零时直接结案 |
| 审核确定普通失败 | 核销保留的费用，用户扣款同时受授权上限和实际费用限制 |
| 审核确定平台原因 | 释放剩余费用，用户总扣款为零 |
| 已看到发送交易，但最终性、seqno 或收发结果尚未证实 | 保留冻结，继续查询或进入核查。单凭签名到期、超时或暂时缺少收款交易，无法确认本金的去向 |

失败费用按发送交易的 `total_fees` 与钱包余额差核对。平台历史存储费单独保存，全额由平台承担。App 与审核页使用平台失败交易哈希打开浏览器，显示实际支付的总费用、已退美元及用户实际承担的金额。已证实失败时，后台恢复列表的 `failed` 表示链上结果；费用判责进度在美元原单的 `failure_review` 或 `failed` 状态中查看。已结案的消息可重查，同一签名和原冻结单只结算一次。升级前已进入恢复队列 `review` 的旧单，可对原请求执行 `ton_recovery -action retry` 并填写原因，再核验原交易。[测试网与账本记录](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md#business-61-原生-ton-提现失败)

## App 本人测试 USDT 提现试算

Android App 的本人美元提现页可选择 TON Testnet 的项目测试 USDT。启用 `Withdrawal.TONPreview.JettonFeeBudgetNano` 后，`GET /v1/user/withdrawal-channel` 返回 `tonUsdtPreviewEnabled=true`。预算单位为 nanoton，默认零表示关闭。沿用原生 TON 的平台 V4R2、TonAPI 地址和美元限额。TON 端点须配置项目测试 master `0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e`，报价表须同时包含这枚 USDT 和原生 TON。两种美元汇率沿用行情配置与有效期。测试采用的 5,000,000 nanoton 上限仅用于验证。

App 登录后向 `POST /v1/user/withdrawals/ton-usdt-preview` 提交 `recipient`、`totalUsd`，未部署的普通钱包还须提交可核对派生地址的 `publicKey`。Mini App 调用返回 403。服务端先检查用户可用美元能否覆盖整个支出上限，再按下式计算最多可发送的六位小数代币数量。费用预算占尽上限返回 `WITHDRAWAL_BUDGET_TOO_LOW`，可用美元不足返回 `INSUFFICIENT_BALANCE`。平台缺少 USDT 库存或缺少先行垫付的 TON、节点轨迹不完整、预计总费用超预算时，本次试算失败。

```text
固定 USDT 数量 = 向下取六位小数((美元总上限 − TON 预算 × TON/USD) ÷ USDT/USD)
预计美元扣款 = 向下取美分(USDT 数量 × USDT/USD + (预计网络费 + 预计新增储备) × TON/USD)
```

| 返回字段 | App 展示与核对 |
| --- | --- |
| `netUsdt`、`usdPerUsdt`、`usdPerTon` | 分别展示预计到账的测试 USDT 数量和两种资产的美元汇率 |
| `networkFeeTon` | 平台承担的本次发送网络成本。按平台普通钱包与平台代币钱包的合计净支出，扣除两者的历史存储费、收款所有者的 1 nanoton 通知款和新增代币账户储备计算 |
| `accountFundingTon`、`accountFundingUsd` | 此笔实际预计补入收款代币账户的储备和等值美元，已计入预计总扣款。正数才展示，零则不显示该项。首次补入和已有账户补储分别说明 |
| `firstReceipt` | 本次是否将部署该 USDT 的收款代币账户。独立于所有者普通钱包的部署状态和需要补入的金额 |
| `feeBudgetTon`、`estimatedDebitUsd`、`expiresAt` | 网络费与补储的合计上限、预计美元扣款、报价到期时间 |

服务端使用与测试网出款执行器相同的 Jetton 转账消息结构模拟，校验测试 master 与钱包代码、收款人、数量、query ID、退款地址及五笔交易之间的消息。平台转给自己代币钱包的 0.05 TON 是临时垫款。合约将余款退回平台，通知进入用户普通钱包，USDT 记在该用户的代币账户。本试算接口不写单。原单与冻结见下节。[首次、复用与预存对照](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md#ton-testnet-本人测试-usdt-提现试算) · [费用审核](../design/链上资金费用逐项审核.md) · [Jetton 转账与退款规范](https://github.com/ton-blockchain/TEPs/blob/master/text/0074-jettons-standard.md)

## App 本人测试 USDT 提现原单与美元冻结

升级到 business 62，配置本地开发环境的 mock 风控，在已有 Jetton 试算配置上启用 `Withdrawal.EnableTONUSDT`。通道响应的 `tonUsdtEnabled` 表示 App 可创建并确认订单。此开关独立于原生 TON。仅开启试算时仍可查询费用。收款代币账户属于项目测试 USDT 的指定 master。

App 通过 `POST /v1/user/withdrawals/quote` 提交 `assetId`、`recipient`、`totalUsd`，收款人的普通钱包尚未部署时同时提交 `publicKey`。服务器核对收款人及两种资产的原单汇率，保存 USDT 到账量、TON 网络费、预计新增储备、合计预算和报价到期时间。订单响应中的 `jettonReceipt` 为 `first` 或 `existing`，分别表示首次部署代币账户或复用已有账户。两种情况下，预计补储 `estimatedStorageTon` 大于零才提示用户承担金额，并同时展示 `estimatedStorageUsd`。`estimatedFeeQuantity` 只含网络费，`feeQuantity` 是网络费与补储的合计上限，预计美元扣款只在合计后向下取到美分。

用户确认时向原单的 `POST /v1/user/withdrawals/{idx}/confirm` 发送原单的 `storageFundingRule`，business 62 的补储授权为 `a05_ton_usdt_storage_v1`。首次补储与已有账户补储均由提现人在美元上限内承担实际新增部分。报价前检查整个美元上限，确认时在同一事务内检查可用余额并冻结全额。余额不足拒绝，重复确认复用原冻结。审核前或待执行时可以撤销，全额恢复可用余额；关闭通道后仍可查询和撤销原单。

本节记录 business 62 的原单与冻结。成功出款使用下节的新条款，失败承担规则在费用审核表中单列。[冻结与撤销验证](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md#business-62-测试-usdt-原单与冻结) · [费用审核](../design/链上资金费用逐项审核.md)

## App 本人测试 USDT 提现出款与成功结算

Business 63 使用 `a05_ton_usdt_success_v1` 作为新订单的 `storageFundingRule`。用户确认固定的到账 USDT 数量、原单 USDT/USD 和 TON/USD 汇率以及合计费用上限。原来只确认补储的 `a05_ton_usdt_storage_v1` 订单可以查询，已冻结的可以撤销。对这种旧单执行签名步骤会释放待执行冻结并要求重新报价。

**费用归属。** 用户在授权上限内承担本次实际网络费与实际新增收款代币账户储备。平台普通钱包及发送代币账户历次交易之间累积的存储费由平台承担。收款代币账户将 1 nanoton（0.000000001 TON）随到账通知转给收款人普通钱包，该金额也由平台承担。App 在预计补储为正时提示预计金额，成功账单在实际补储为正时展示最终金额。[TON 存储费用](https://docs.ton.org/tblkch.pdf) · [Jetton 转账与通知规范](https://github.com/ton-blockchain/TEPs/blob/master/text/0074-jettons-standard.md)

本地 App 使用原有 `Withdrawal.EnableTONUSDT`、试算配置和 mock 风控，并在 `TONRecovery.JettonMaster` 指定项目测试 master。下面的命令从 `backend/` 执行，金额和地址须与原单一致。授权时重新模拟并核对原单条件与待签名消息。若原单预计补储为零，签名前发现需补储，系统释放冻结并要求重新确认。

```bash
go run ./tools/ton_withdrawal_testnet -f "$WITHDRAWAL_CONFIG" -action authorize -order "$ORDER_IDX" -asset "ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e" -recipient "$RECIPIENT_RAW" -total-usd 0.07 -sponsor-key-file "$TON_TEST_SEED_FILE"
go run ./tools/ton_withdrawal_testnet -f "$WITHDRAWAL_CONFIG" -action step -order "$ORDER_IDX"
```

恢复器按原签名追踪平台钱包、发送代币账户、收款代币账户、收款通知和退回平台余款这五笔最终交易。确认同一笔 USDT 已到账、余款已退回，再以交易费用、消息金额及相关账户余额变化交叉核对。成功时按下式原子核销原冻结，只在最终美元合计上向下取到美分。订单保存完整证据，重复恢复可以在本地核验原签名、原收款交易及代币入账事件。

```text
实际扣款 = 向下取到美分(固定 USDT 数量 × 原单 USDT/USD
          + min(实际网络费 TON + 实际补储 TON, 原单费用预算 TON) × 原单 TON/USD)
退回可用美元 = 原冻结美元 − 实际扣款
```

结果未明时保留冻结并继续核验原签名。最终失败处理见下节。[实转与恢复记录](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md#business-63-测试-usdt-出款与成功结算) · [费用审核表](../design/链上资金费用逐项审核.md)

## App 本人测试 USDT 提现失败结算

Business 64 的新单包含 `failureFeeRule=a05_ton_usdt_failure_v1`。App 按原单显示失败费用上限，确认时同时提交这项授权和成功费用条款。Business 63 的原单继续适用当时的授权，最终失败全额退回。

恢复器从原签名消息体定位平台 V4R2 交易。自动认定付款动作跳过时，需要核验目标代币账户由项目 master 派生，用原单数量、收款人、附带 TON、退款地址及 query ID 重建已签名的转账，确认交易已最终上链、钱包序号推进、唯一付款动作被跳过、发出消息数为零。此时资金尚未进入任何下游账户，平台钱包的前后余额差必须与总费用相符。

| 链上核验与责任 | 美元处理 |
| --- | --- |
| 平台余额连原单应垫的 0.05 TON 都不足，或旧单未授权失败扣费 | 释放原冻结，用户承担零美元 |
| 已证实未付款，责任待定 | 从本单网络实耗扣除平台历史存储费，以授权的 nanoton 预算封顶，按原单 TON/USD 换算并向下取到美分。原子退回其余美元，可能应付的部分单独冻结 |
| 审核结案 | 普通失败核销这部分费用。平台原因释放全部余款。原交易恢复和同一审核决定可重复执行 |
| 平台发送方代币账户库存不足并已收到退回款 | 核对项目 master 派生的钱包、已知合约代码及余额错误码 47。代币状态须保持一致，唯一退回的消息须已进入原平台钱包，整个轨迹最终完成。平台承担全部网络费，退回原单全部美元 |
| 收款代币账户因接收锁拒收，代币已全额回到平台 | 核对原签名的四笔最终交易，验证收款代币状态未变、退回消息对应原数量、平台代币账户记回原数量。按责任待定处理，先退本金与未用预算。旧单未授权失败扣费则全退 |
| 已观察到拒收，退回仍未证实 | 保留原冻结，继续追踪原签名。如有其他代币收发夹在转出和退回之间，恢复器按平台代币账户的历史逐笔核对。历史尚未齐全时等待补齐，状态冲突或操作类型不支持时进入恢复审核 |

失败账单显示实际到账 0 USDT、总网络支出、退回美元、仍在审核的费用和最终承担金额。App 和后台审核页可打开同一笔平台失败交易。[逐项费用审核](../design/链上资金费用逐项审核.md) · [测试网及账本验证](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md#business-64-测试-usdt-提现失败)

接收锁场景已用同字节码的独立测试合约实转。每笔项目提现均按其原单 master 和双方所有者重新派生代币账户。可归于本单的网络费取平台普通钱包和代币账户的合计净支出，再扣平台自身历史存储费。收款账户自行支付的历史存储费由其链上余额承担。[四笔实转与复验方式](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md#收款代币账户拒收后的全额退回)

出款与退回之间还有其他转账时，按原单的发送和退回交易限定逻辑时间范围，用前一区块的代币数据和连续交易记录还原平台代币数量及 TON 余额。核验通过后，账单只采用本单的网络实耗。可复核的交错操作包括成功的代币转出、代币入账和内部转账的退回。起始快照、账户状态、退回消息或费用无法对应时，保留原冻结。[交错转账的实转与限制](../design/工程工作记录/05-钱包与链上通道/5.6-美元余额链上转出/04验证记录.md#平台代币账户交错转账与退回)

## A09 原生 TON 商户结算

business 125 复用上述 V4R2 签名、双方交易核验和无密钥恢复。商户结算使用独立请求前缀和出款记录，执行前核对商户原单、已确认报价及签名消息体。按[商户结算实施记录](../design/工程工作记录/06-商户与支付结算/6.9-商户结算/03实施记录.md#ton-testnet-原生-ton-商户结算)配置，实际净增和扣款见[实转核对](../design/工程工作记录/06-商户与支付结算/6.9-商户结算/04验证记录.md#ton-testnet-原生-ton-商户结算)。

## 商户结算到项目测试 USDT

business 126 沿用 TON Testnet 隔离签名工具。商户申请、审核与个人提现分别控制，配置见[商户结算实施记录](../design/工程工作记录/06-商户与支付结算/6.9-商户结算/03实施记录.md#ton-testnet-项目测试-usdt-商户结算)。签名前逐单核实固定代币量与补储授权，恢复按原消息体和项目 Jetton 主合约验证收款及退回余款。实测见[首次收款与复用](../design/工程工作记录/06-商户与支付结算/6.9-商户结算/04验证记录.md#ton-testnet-项目测试-usdt-商户结算)。
