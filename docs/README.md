# DexWallet 项目文档

更新日期：2026 年 12 月 1 日。

DexWallet 提供美元账户与链上钱包协同的收付款能力，通过任务、好友助力和积分奖励引导用户使用。用户端以「钱包／奖励／记录」组织，商户端完成收单与结算，平台端负责审核、异常恢复和资金核对。

最新产品定位：App 是完整用户端，提供任务、奖励提现、中心化钱包及全部用户链上功能；Telegram Mini App 是先行发布的精简版，只提供其中的任务与奖励提现、中心化钱包。两端奖励均先转入美元余额，链上提现须在 App 操作；App 首版保留四链九资产组合，两端共享同一产品账户与账单。小程序的收付款页面、共享账单和下载引导已接通，当前官方分发入口待发布。[5.7 钱包页面联调](design/工程工作记录/05-钱包与链上通道/5.7-钱包页面联调/03实施记录.md)。产品范围详见 [客户端范围](product/01项目总览.md#客户端与资产范围) 与 [本次决议](decisions/决议与待落实事项.md#2026-11-04-mini-app-与-app-客户端分工调整)。

本分支将历史需求与最新交互设计重新整理为一套项目定义。以下文档是本分支的当前入口；已建立产品与工程设计，并完成 1.1 最小工程初始化、1.2 隔离契约示例与生成/迁移工具链、1.3 后端公共基础、1.4 三端前端骨架及 1.5 本地开发与隔离测试环境；2.1 已建立 [用户模型与 idx](engineering/用户模型.md)，2.2 已建立内部鉴权，2.3 已接通 [公开登录与产品 JWT](engineering/用户鉴权.md)、响应头续签及 30 秒用户缓存；2.4 已接通用户端登录、账户资料与身份管理，2.5 已接通 [后台鉴权及 super 工具](engineering/后台鉴权.md)，已完成认证和缓存的可维护性简化（Redis 验证码、取消操作回放、三端复用）；3.1 已接通 [账户模型与余额查询](design/工程工作记录/03-资金账户与账本/3.1-账户与金额模型/03实施记录.md)，3.2 已建立 [内部记账与本人流水](engineering/账本与流水.md)，记录页已接入；3.3 已建立 [占用、核销、释放及本人明细](engineering/占用与释放.md)；3.4 已建立 [内部美元互转单据、请求幂等与失败恢复](engineering/幂等与事务.md)；3.5 已建立 [事务事件与持久化后台任务](engineering/持久化后台任务.md)、有限重试、租约恢复和运维工具，当前代码数据库要求 business 106，用户订阅通知处理器待接入；用户订阅后通过邮箱/TG Bot 通知的需求已预留，按最新决议在收尾 8.2–8.3 配置并验证真实收发，见 [通知预留记录](design/工程工作记录/03-资金账户与账本/3.6-美元余额互转与账单/01讨论记录.md)；3.6 已实现 [美元余额互转、个人收款码与账单](engineering/美元余额互转.md)，含多方案限额和换绑限制。4.1 已实现 [任务基础与 Telegram 频道 mock 样例](engineering/任务基础.md)，包含任务列表、详情、身份资格和只读关注检查；4.2–4.5 已接通 [任务领奖、Pro、邀请与原子结算](engineering/任务领奖与奖励结算.md) 的本地 mock 全流程；4.6 已接通 [积分抽奖](engineering/积分抽奖.md) 的本地单次扣分/奖励结算与恢复。App 测试收银台已接通[到期未执行核验](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#已补签原单的到期核验)，并已验证[美元余额加 Devnet SOL 的组合付款与整单结账](design/工程工作记录/06-商户与支付结算/6.6-组合支付/04验证记录.md#2026-12-11-组合付款实转与原交易恢复)。Business 88 已验证[组合付款终止后的独立 SOL 退款](design/工程工作记录/06-商户与支付结算/6.6-组合支付/04验证记录.md#2026-12-11-安全终止后独立-sol-退款)。Business 89 已接通[退款失败与安全重试](design/工程工作记录/06-商户与支付结算/6.6-组合支付/04验证记录.md#退款失败与有效窗口验收)。Business 90 已接通[长期未决签名人工分派与复核](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#逾期原签名的人工分派)。App 已接通[美元余额加 Devnet USDC 的预留、原钱包签名与受理](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#devnet-usdc-组合付款签名与受理)，已验证[平台补签、USDC 首次开户与复用实转、原签名恢复及整单结账](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#devnet-usdc-组合付款实转与整单结账)。Business 91 已验证[USDC 独立入款的全额原路退款、账户重建与两项费用结算](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#devnet-usdc-独立入款退款)。App 已验证[Devnet 项目测试 USDT 组合付款及独立入款退款](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#devnet-项目测试-usdt-组合付款与退款)。business 92 已接通 App [美元余额加 Base Sepolia ETH 的预留、签名、整单结账和原路退差](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#base-sepolia-eth-组合付款与正常退差)。business 93 已接通[安全终止后独立 ETH 入款的核验与全额原路退款](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#base-sepolia-eth-独立入款退款)。App 已接通[美元余额加 Base Sepolia USDC 的三项预留、原钱包签名、整单结账和正常退差](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#base-sepolia-usdc-组合付款与正常退差)。business 94 已接通[安全终止后独立 USDC 入款的核验、费用授权与全额原路退款](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#base-sepolia-usdc-独立入款退款)。App 已接通[美元余额加 Nile TRX 或项目测试 USDT 的只读试算](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#tron-nile-组合付款试算)，暂不开放这两条组合付款的签名与扣款。business 95 已接通 App [美元余额加 TON Testnet 原生 TON 的三项预留、钱包签名、整单结账与退差](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#ton-testnet-原生-ton-组合付款与整单结账)，business 96 已接通[原单安全终止后独立 TON 入款的核验和原路退款](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#ton-testnet-原生-ton-独立入款退款)。App 已接通[美元余额加 TON Testnet 项目测试 USDT 的整单结账、退差和独立退款](design/工程工作记录/06-商户与支付结算/6.6-组合支付/03实施记录.md#ton-testnet-项目测试-usdt-组合付款与独立退款)，business 97 已验证两种资产的实转、正常退差和安全终止后的独立退款，执行默认关闭。详见[6.6 组合支付验收](design/工程工作记录/06-商户与支付结算/6.6-组合支付/04验证记录.md#组合支付阶段验收)。6.7 已接通[商户付款签名通知、主动查单、投递记录与重试](design/工程工作记录/06-商户与支付结算/6.7-商户通知/03实施记录.md)，回调需单独配置平台签名密钥，默认关闭。6.8 首批已接通[纯美元余额整单退款、商户占用、平台审核与退款通知](design/工程工作记录/06-商户与支付结算/6.8-退款/03实施记录.md)，限本地开发环境。已接通[Devnet 纯 SOL 退款的报价、商户占用和平台审核](design/工程工作记录/06-商户与支付结算/6.8-退款/03实施记录.md#devnet-纯-sol-出款与结算)，已验证实际出款、结账和恢复。business 102 已接通[商户追加退款 Gas 授权](design/工程工作记录/06-商户与支付结算/6.8-退款/03实施记录.md#商户追加退款-gas-授权)。business 103 已接通[Devnet 纯 USDC 整单退款、独立开户储备授权与实耗结算](design/工程工作记录/06-商户与支付结算/6.8-退款/03实施记录.md#devnet-纯-usdc-整单退款)。business 104 已验证[Devnet 项目测试 USDT 商户整单退款与原签名恢复](design/工程工作记录/06-商户与支付结算/6.8-退款/03实施记录.md#devnet-项目测试-usdt-整单退款)，四项费用规则待审，默认只读。business 105 已接通[Base Sepolia 纯 ETH 整单退款、实耗结算与追加授权](design/工程工作记录/06-商户与支付结算/6.8-退款/03实施记录.md#base-sepolia-纯-eth-整单退款与结算)。business 106 已接通[Base Sepolia 纯 USDC 整单退款、双汇率和实耗结算](design/工程工作记录/06-商户与支付结算/6.8-退款/03实施记录.md#base-sepolia-纯-usdc-整单退款与结算)，四项费用规则待审，默认仅试算，组合退款待实施。真实频道、公开充值、商户付款和链上通道尚未开放。原有 112 份文件原样保存在 [历史归档](archive/README.md)，旧 Word 和原型不代表新版界面。

4.7 运行配置、接口和开放边界见 [奖励转入美元余额](engineering/奖励转入美元余额.md)。真实评分未接通，生产不默认放行。

5.6 已接通 [Solana Devnet 美元提现、平台出款与冻结核销](engineering/测试网美元链上转出.md)。App 可提交并在签名前撤销，Mini App 可查本人记录；已验证原生 SOL 实转、原签名恢复及唯一核销。最终失败可先退回本金，再按责任结算已授权的实际 Gas。已验证[本人 USDC 提现至已开户的钱包](engineering/测试网美元链上转出.md#solana-devnet-本人-usdc-提现)及两个独立汇率下的费用计算。[本人项目测试 USDT 提现](engineering/测试网美元链上转出.md#solana-devnet-本人测试-usdt-提现)已验证指定 mint 到账、零开户支出与原签名恢复。 [Base Sepolia 本人 ETH 提现](engineering/Base测试网美元提现试算.md)已接入原单确认、冻结、平台签名和按最终实耗结算。[Base Sepolia 本人 USDC 提现](engineering/Base测试网美元提现试算.md#本人-usdc-提现与美元结算)已接入双汇率建单、原交易恢复和美元核销，保留按收款地址只读试算的入口。 [本人 Nile TRX 提现](engineering/TRON平台出款执行.md#app-本人-trx-提现与实耗结算)已验证已激活普通钱包真实到账、带宽覆盖时费用为零，以及按原交易恢复与核销。 [Nile 项目测试 USDT 提现网络费用](engineering/TRON平台出款执行.md#a05-本人提项目测试-usdt-的网络成本)已按两种收款地址试算，并与历史实转核对。 [本人 Nile 项目测试 USDT 提现](engineering/TRON平台出款执行.md#app-本人项目测试-usdt-提现)已验证按原单到账、Energy 和带宽实耗结算及重复恢复。 TON Testnet 已对[原生 TON 发往已部署和未部署钱包的实际到账与费用](engineering/TON平台出款执行.md#a05-本人提原生-ton-的到账与费用)完成同额实转对照。

5.6 已在 business 60 接通 [TON Testnet 本人原生 TON 提现、原单签名与成功结算](engineering/TON平台出款执行.md#app-原生-ton-提现出款与成功结算)，已验证未部署钱包实际到账、美元退款和重复恢复。Business 61 已接通[原生 TON 跳过付款时的退款和判责](engineering/TON平台出款执行.md#原生-ton-提现失败结算)。 App 已接通 [TON 测试 USDT 提现试算、首次收款和预存对照](engineering/TON平台出款执行.md#app-本人测试-usdt-提现试算)。Business 62 已接通[本人测试 USDT 提现原单、补储授权与美元冻结](engineering/TON平台出款执行.md#app-本人测试-usdt-提现原单与美元冻结)。Business 63 已完成[测试 USDT 提现签名、实收与美元结算](engineering/TON平台出款执行.md#app-本人测试-usdt-提现出款与成功结算)。Business 64 已接通[测试 USDT 未发出或平台代币库存不足时的退款与费用审核](engineering/TON平台出款执行.md#app-本人测试-usdt-提现失败结算)。

## 阅读顺序

4.2–4.5 已按 [联合方案](design/工程工作记录/04-任务与奖励/4.2-任务执行与领奖/02实施方案.md) 实施并完成本地 mock/隔离数据库/浏览器验证，涵盖首奖、Pro、邀请助力、分成和断网恢复。运行和接口见 [任务领奖与奖励结算](engineering/任务领奖与奖励结算.md)，验证不代表真实 Telegram 频道已经接入。4.6 已接通 [积分抽奖](engineering/积分抽奖.md) 的本地流程，候选奖表未开放生产；4.7 已接通奖励转入、独立风控 mock、后台审核与恢复；4.8 已接通 [邀请成果及运营后台](engineering/任务与奖励运营.md)，数据库 business 15；已接入 [Android App 基础](engineering/Android应用基础.md) 与 5.1 首批 TON 外部连接；已接通 [Android 内置钱包创建、导入、备份与本机密钥库](engineering/Android本机密钥库.md)；5.2 首批已接通 [四链资产查询、搜索与收藏](engineering/链上资产查询.md)；第二批已接通 [链上收款码与转账准备](engineering/链上收款与转账准备.md)；5.3 已接通 [Solana 到账核验与事件去重](engineering/Solana到账核验.md)、[Base 普通 ETH 与 USDC 核验](engineering/Base到账核验.md)、[TRON TRX 与 USDT 核验](engineering/TRON到账核验.md)、[TON 与 USDT（Jetton）核验](engineering/TON到账核验.md)，数据库 business 36，Base 内部 ETH 已通过真实历史轨迹核验与隔离持久化验证；已建立 [TON 平台出款意图、签名核验与广播恢复](engineering/TON平台出款执行.md)，已完成独立测试签名进程、0.01 TON 与 0.1 测试 USDT 实转和收款追踪；已接通测试网原消息持久恢复调度，Solana Devnet 已完成[SOL、USDC 与测试 USDT 平台出款及自动恢复](engineering/Solana平台出款执行.md)，并已接通 [Base Sepolia ETH、USDC 平台出款及自动恢复](engineering/Base平台出款执行.md)，TRON Nile 已完成[TRX、测试 USDT 平台出款及自动恢复](engineering/TRON平台出款执行.md)，四条测试网已接通[收款地址批量登记、库存查询、自动分配与到账归属](engineering/链上收款归属.md)，TON Testnet 已接通[自动到账监听与断点补扫](engineering/TON到账监听.md)，Solana Devnet 已接通[SOL、USDC 与测试 USDT 自动到账监听](engineering/Solana到账监听.md)，Base Sepolia 已接通[普通 ETH、合约内部 ETH 和 USDC 自动到账监听](engineering/Base到账监听.md)，TRON Nile 已接通[TRX 和测试 USDT 自动到账监听](engineering/TRON到账监听.md)；5.4 已接通 Android App 的[测试网本人充值报价、Kraken 美元行情、Solana Devnet 按钱包询价、Base Sepolia USDC 与原生 ETH 签名前估费、TRON Nile 原生 TRX 与测试 USDT 委托资源估算、TON Testnet 原生 TON 与测试 USDT 的 W5 中继估费](engineering/测试网充值报价.md)，并已支持[钱包报价确认与按编号查回](engineering/测试网充值报价.md#钱包报价确认)，Solana Devnet 已接通[本人 SOL 充值订单及用户签名受理](engineering/测试网充值报价.md#solana-devnet-本人-sol-充值签名受理)及[平台补签、广播恢复与最终收款核验](engineering/测试网充值报价.md#solana-devnet-本人-sol-充值执行)及[本人测试美元入账、账单与恢复](engineering/测试网充值报价.md#本人-sol-充值入账与账单)，并已验证[本人 USDC 充值的首次开户与复用](engineering/测试网充值报价.md#solana-devnet-本人-usdc-充值)及[本人测试 USDT 充值](engineering/测试网充值报价.md#solana-devnet-本人测试-usdt-充值)，并已接通[Base Sepolia 本人 USDC 代付充值](engineering/测试网充值报价.md#base-sepolia-本人-usdc-充值)及[原生 ETH 委托充值](engineering/测试网充值报价.md#base-sepolia-本人原生-eth-充值)，以及[TRON Nile 本人 TRX 委托带宽充值](engineering/测试网充值报价.md#tron-nile-本人-trx-充值)及[测试 USDT 委托资源充值](engineering/测试网充值报价.md#tron-nile-本人测试-usdt-充值)，以及[TON Testnet 本人原生 TON 中继充值](engineering/测试网充值报价.md#ton-testnet-本人原生-ton-充值)与[本人测试 USDT 中继充值](engineering/测试网充值报价.md#ton-testnet-本人测试-usdt-充值)，并已验证[Solana Devnet SOL 代他人充值与受益人入账](engineering/测试网充值报价.md#solana-devnet-sol-代他人充值)及[Devnet USDC 代他人充值的首次开户与复用](engineering/测试网充值报价.md#solana-devnet-usdc-代他人充值)，以及[Solana Devnet 项目测试 USDT 代他人充值](engineering/测试网充值报价.md#solana-devnet-测试-usdt-代他人充值)，并接通[Base Sepolia USDC 代他人充值](engineering/测试网充值报价.md#base-sepolia-usdc-代他人充值)及[Base Sepolia 原生 ETH 代他人充值](engineering/测试网充值报价.md#base-sepolia-原生-eth-代他人充值)，并完成[TRON Nile 原生 TRX 代他人充值](engineering/测试网充值报价.md#tron-nile-原生-trx-代他人充值)及[TRON Nile 测试 USDT 代他人充值](engineering/测试网充值报价.md#tron-nile-测试-usdt-代他人充值)及[TON Testnet 原生 TON 代他人充值](engineering/测试网充值报价.md#ton-testnet-原生-ton-代他人充值)及[TON Testnet 测试 USDT 代他人充值](engineering/测试网充值报价.md#ton-testnet-测试-usdt-代他人充值)。生产签名隔离与正式充值仍待落实；独立 TG 授权和链上资金操作继续分批实施。

3.6 已按 2026-11-13 指令更新 [最终方案](design/工程工作记录/03-资金账户与账本/3.6-美元余额互转与账单/02实施方案.md)：登录后核对并确认，无付款密码或每笔验证码；个人无金额码、商户固定订单金额和可分配限额保持，补齐直接/分步换绑判定。链上后续明确签名责任、组合安全终止、报价受理与失败 Gas 来源；逐通道参数和费用承担未批准项仍须落实。3.6 纯余额接口和页面已实现，部署配置与历史回填说明见 [工程说明](engineering/美元余额互转.md)。

| 读者与目的 | 文档 |
| --- | --- |
| 理解产品、用户和范围 | [项目总览](product/01项目总览.md) |
| 核对账户、权限、资金与奖励规则 | [业务规则](product/02业务规则.md) |
| 理解充值、转账、支付、退款及结算 | [钱包与支付](product/03钱包与支付.md) |
| 逐条审核链上费用承担与扣费口径 | [链上资金费用逐项审核](design/链上资金费用逐项审核.md) · [现有实现与 Gas 宗旨的差异](design/Gas费用历史核查.md) |
| 理解任务、邀请、Pro、抽奖及奖励转入 | [任务与奖励](product/04任务与奖励.md) |
| 理解商户经营与平台处理职责 | [商户与平台](product/05商户与平台.md) |
| 制作整体原型 | [信息架构与交互原则](design/01信息架构与交互原则.md) |
| 制作用户端界面 | [用户端界面](design/02用户端界面.md) |
| 制作后台界面 | [商户与平台界面](design/03商户与平台界面.md) |
| 拆分领域、数据和接口 | [系统架构与契约](design/04系统架构与契约.md) |
| 开始工程工作 | [开发规范](engineering/开发规范.md)、[工程结构与基础工具](engineering/工程结构.md)、[契约生成与迁移](engineering/契约生成与迁移.md)、[后端公共基础](engineering/后端公共基础.md)、[前端公共基础](engineering/前端公共基础.md)、[开发与测试环境](engineering/开发与测试环境.md)、[实施路线](engineering/实施路线.md) |
| 逐项讨论工程落地步骤 | [工程阶段与工作清单](engineering/工程阶段与工作清单.md)：八阶段、52 个工作项，含依赖、边界与完成条件，当前为讨论稿 |
| 记录各功能的开发过程 | [工程工作记录目录](design/工程工作记录/README.md)：按阶段与工作编号保存讨论、方案、实施和验证记录 |
| 核对覆盖与验收结果 | [验收与场景追踪](testing/验收与场景追踪.md) |
| 区分决议、方案、未落实条件 | [决议与待落实事项](decisions/决议与待落实事项.md) |

6.1 已接通[商户账号归属、开通审核及测试网结算地址审核](design/工程工作记录/06-商户与支付结算/6.1-企业与商户/03实施记录.md)。6.2 已接通[商户接口凭据管理、请求验签与防重放](design/工程工作记录/06-商户与支付结算/6.2-商户接口认证/03实施记录.md)。6.3 已接通[商户固定金额订单、收款码与到期关闭](design/工程工作记录/06-商户与支付结算/6.3-订单管理/03实施记录.md)。6.4 已接通[开发环境商户美元余额支付、应付入账及原单查回执](design/工程工作记录/06-商户与支付结算/6.4-余额支付/03实施记录.md)。6.5 已完成 [Solana Devnet SOL、USDC 和项目测试 USDT，以及 Base Sepolia USDC、原生 ETH 商户付款与退差结算](design/工程工作记录/06-商户与支付结算/6.5-链上支付/03实施记录.md)。

## 使用约定

规则分为「已确认」「本版方案」「待落实」：已确认事项继承用户决议；本版方案是本轮选择的设计和默认值；待落实事项需要具体配置、技术证据或产品决策才能开放对应能力。不能将原型值直接作为生产承诺。

业务规则集中在产品文档，页面文档描述如何呈现和操作，工程文档描述如何实现一致性，验收文档描述可观察结果。新增需求先更新归属文档，再同步受影响的引用与场景，不另起一套矛盾口径。

## 当前验证入口

在仓库根目录执行 `python3 scripts/check_docs.py`，检查新版文档本地链接、代码块、场景编号与归档完整性；执行 `git diff --check` 检查待提交差异。该检查不代替业务实现、钱包兼容、链上通道或原型可用性测试。

module/workspace 的准备、版本与检查命令见 [工程结构](engineering/工程结构.md)。1.2 的生成、编译与独立 MySQL 验证见 [契约生成与迁移](engineering/契约生成与迁移.md)，不表示正式应用已联通。

1.3 已有可运行健康接口与公共运行能力，启动、配置和独立依赖测试见 [后端公共基础](engineering/后端公共基础.md)；正式业务接口仍随所属模块建立。

1.4 三端启动、路由、启动适配、请求、国际化与独立验证入口见 [前端公共基础](engineering/前端公共基础.md)。已开放业务页面以本页当前交付范围为准，其余页面展示未开放状态；健康联通样例仅开发可用。

1.5 本地配置、受限测试账号、分层检查和精确恢复清理见 [开发与测试环境](engineering/开发与测试环境.md)，已完成独立 checkout 验收。正式部署与业务能力仍由后续工作项落实。
