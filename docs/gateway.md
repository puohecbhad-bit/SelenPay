# SelenPay 易支付支付接入中间件

## 服务定位

SelenPay Cloud 是支付接入与回调中间件，不是结算方或资金平台。运营方由个人独立运营，不具备且不提供结算、分账、提现、资金托管或代收资质，资金不经过 SelenPay Cloud。

SelenPay Cloud 与数字发、云猫寄售（CatFK）不存在隶属、代理、合作、授权、官方运营或背书关系，仅提供对这些第三方店铺接口的技术接入中间件。商户款项直接由商户配置的数字发、CatFK 或相关支付渠道按其规则处理，资金不经过 SelenPay Cloud。SelenPay Cloud 不经手、保管、划转或结算商户资金。AI Gateway 是商户业务系统，负责余额、兑换码、发货和履约。本页的“网关”仅指协议接入和回调中间件，不表示资金清分或收款资质。

## 部署和配置

服务使用 Go 1.27.5、CGO 和内嵌静态页面。源码构建需要 C 编译器。先执行 `cd frontend && npm ci && npm run build && cd ..` 生成静态资源。再在本模块目录执行 `go test ./...`、`go vet ./...` 和 `go build .`。直接启动二进制时从进程环境读取配置，Compose 从同目录的 `.env` 注入配置。

| 变量 | 含义 |
|---|---|
| `PUBLIC_URL` | 网关公网 HTTPS 源，仅协议、主机与可选端口 |
| `CLOUD_VAULT_KEY` | 独立的加密主密钥，至少 32 字节，首次启动前生成，另行保管，切勿随管理员令牌一同轮换 |
| `ADMIN_TOKEN` | 管理令牌，至少 32 字节，建议使用 32 个随机字节的十六进制表示 |
| `DATABASE_URL` | 留空使用工作目录的 gateway.db。也支持 SQLite DSN 或独立 PostgreSQL 数据库的 postgres:// 连接串 |
| `PORT` | Compose 映射的本机端口，默认 8080 |
| `LISTEN_ADDR` | 直接运行默认只监听 127.0.0.1:8080，镜像内监听 :8080 |
| `SHUZIFA_PROXY_URL` | 可选的店铺访问代理，不用于商户通知 |

首次启动自动建表。SQLite 仅用于单实例。多副本部署共享 PostgreSQL 及相同的公网地址、管理配置，先启动一个实例完成初始化。网关不读写 TokenRouter 数据库。数据库保存商户密钥、店铺令牌和收银台凭据，限制数据库和备份访问，使用加密存储，定期备份。更改 PostgreSQL 配置不会迁移 SQLite 数据。

反代全部支付路径，保留请求体和查询参数。禁止缓存，不记录查询串、认证头、收银台路径令牌或请求体。尤其是 V1 查询可能通过 URL 传递商户密钥。对 `/admin` 及子路径限制来源和请求频率，检查 `GET /health` 确认数据库连通。该检查不代表店铺或商户回调可用。

## 管理会话

管理页面仅使用 `PUBLIC_URL` 的 HTTPS 源。反代需保留原始 Host（含非默认端口），覆盖写入 `X-Forwarded-Proto: https`，禁止外网直连上游 HTTP 端口。HTTP 访问 `/admin` 会跳转至配置的公网地址。管理 POST 要求同源 Origin 与 JSON 请求体。登录和退出接口也应限制来源和频率。

`POST /admin/login` 接收含 `token` 的 JSON。登录成功后浏览器保存 `__Host-SelenPay` 会话 Cookie，属性为 Secure、HttpOnly、SameSite=Strict 和 Path=/，无 Domain。页面刷新通过 `GET /admin/state` 恢复，前端不持久化管理员令牌。会话固定有效 8 小时，服务端只保存带密钥的摘要和到期时间。管理员退出时 `POST /admin/logout` 提交空 JSON 对象，服务端撤销当前会话并清除 Cookie。更换所有副本的 ADMIN_TOKEN 后原会话失效。管理接口不再接受 Bearer 认证。易支付商户的 PID、KEY 和签名协议保持独立。

## 配置顺序

1. 在管理端添加可信店铺 API 地址（数字发 `https://www.shuzifa.com/shopApi` 或云猫寄售（CatFK）`https://catfk.com/shopApi`）、商品 ID 和渠道（这两个平台的店铺 Token 可选）。数字发和云猫寄售（CatFK）均为独立第三方，SelenPay Cloud 与其不存在隶属、代理、合作、授权、官方运营或背书关系，仅提供接口技术接入。支付宝 PC 选 1，微信 Native 选 4，微信 JSPay 选 5。每个渠道单独配置。使用探测功能核对可用渠道、商品和原价。更换 API 地址必须重新提供令牌，商户资金不经过 SelenPay Cloud。
2. 按平台与渠道自动带入费率和最低费用，详见 [平台手续费](cloud.md#平台手续费)。单笔及每日限额单位为元，0 表示不限，按店铺配置项分别计算。优先级数字越小越先使用，同值按 ID 排序。CatFK 的单笔本金上限按该店铺保证金对应的最高本金填写，等于上限时仍可尝试下单。留空或 0 时交给平台判断。不要将保证金余额直接当作上限。数字发无保证金限制。
3. 新增商户，勾选支付方式，填写通知与返回地址允许使用的精确域名，每行一个，可含端口。保存 PID 和 KEY。密钥重置后立即失效的是旧密钥，后续通知使用新密钥。停用商户会阻止新下单，已建单继续对账和通知。停用店铺不影响历史订单查单。
4. TokenRouter 使用 EasyPay 实例，`apiBase` 填网关公网地址，`pid` 和 `pkey` 使用商户凭据，通知地址为业务站点的 `/api/v1/payment/webhook/easypay`，返回地址为业务站点的 `/payment/result`。关闭重复手续费和退款。建议采用页面跳转模式，确保付款前显示手续费。原生 API 模式可能直接显示二维码而忽略金额扩展字段。先用独立商户联调，旧单继续由原实例处理。

## 易支付 V1 支付接口

采用 UTF-8 和 application/x-www-form-urlencoded。协议以[易支付 V1](https://pay.xr876.cn/doc/v1_legacy_api.html)的支付接入流程为范围。没有商户钱包、结算、分账、提现、资金托管、代收、退款和上游关单功能。未实现的操作返回失败，商户信息不提供余额。

| 路径 | 方法与参数 | 结果 |
|---|---|---|
| `/submit.php` | GET 或 POST，签名下单 | 成功以 303 跳到独立收银台 |
| `/mapi.php` | POST，签名下单 | JSON 含 code、msg、trade_no、payurl、qrcode、money、fee、pay_amount |
| `/api.php?act=order` | GET 或 POST，pid、key、out_trade_no 或 trade_no | 单笔订单，status 为 1 表示已付款，待核实返回错误 |
| `/api.php?act=orders` | GET 或 POST，pid、key、page、limit | 商户订单列表 data，页码从 1 开始，默认每页 20，最多 50 |
| `/api.php?act=query` | GET 或 POST，pid、key | 商户 pid、active 和订单总数 orders |

## REST JSON 接口（链接与二维码）

除易支付 V1 外，SelenPay Cloud 提供简洁的 REST JSON 接口，适合自研服务端直接建单并获取收银台链接、二维码原文、二维码图片地址与上游支付链接。不改变既有易支付 V1 协议，也不改变回调格式与服务边界（不经手、不保管、不结算商户资金）。

- **认证**：HTTP 请求头 `Authorization: Bearer <pid>:<key>`，复用意支付应用 PID 与密钥，密钥不进入 URL 查询串。仅允许服务端调用，勿暴露给浏览器。
- **建单**：`POST /api/v1/payments`（`Content-Type: application/json`，拒绝未知字段与多余内容），启用中的商户可调用。
  - 请求体：`out_trade_no`、`type`（`wxpay`/`alipay`）、`money`（两位小数人民币本金）、`name`，可选 `notify_url`、`return_url`、`param`（受应用固定地址与已验证域名白名单约束）。
- **查单**：`GET /api/v1/payments/{id}`（可选 `?by=trade_no` 或 `?by=out_trade_no`，缺省先按 `trade_no` 再按 `out_trade_no` 匹配），停用商户仍可查询历史订单。
- **返回字段**：`pid`、`trade_no`、`out_trade_no`、`name`、`type`、`state`（`pending`/`paid`/`expired`）、`money`、`fee`、`pay_amount`、`param`、`pay_url`（收银台地址）、`qr_code`（上游二维码原文，提取失败时为空）、`qr_image_url`（`/qr/{token}` PNG 图片地址，仅 `qr_code` 非空时提供）、`checkout_url`（上游收银地址）、`created_at`、`expires_at`、`paid_at`（未付为 `null`）。
- **隐私与过期**：仅 `state=pending` 且未过 15 分钟有效期时返回 `pay_url`、`qr_code`、`qr_image_url` 和 `checkout_url`；已支付或已过期统一返回空串。创建中或待核实订单返回 HTTP `409`。错误统一返回 `{"error":{"code":"...","message":"..."}}`。

```sh
curl --silent --show-error --request POST "$PUBLIC_URL/api/v1/payments" \
  -H "Authorization: Bearer $PID:$KEY" \
  -H "Content-Type: application/json" \
  -d '{"out_trade_no":"demo-rest-001","type":"wxpay","money":"10.00","name":"账户充值","notify_url":"https://merchant.example/notify"}'
```

下单传 `pid`、`type`（wxpay 或 alipay）、`out_trade_no`、`notify_url`、`name`、`money`、`sign`、`sign_type=MD5`。支持 `return_url`、`clientip`、`device` 和 `param`。回调和返回地址必须使用已授权的 HTTPS 域名。商户订单号限 1 至 128 个 ASCII 字母、数字、下划线、点、冒号或短横线。使用同一 PID 与商户订单号重试时，金额、名称、方式、回调、跳转和附加参数须保持一致。成功的 JSON 响应使用 code=1，业务错误使用 code=-1，页面跳转失败也返回 JSON。

签名时排除 sign、sign_type 和空值，把其余字段按键名 ASCII 升序排列。用 & 连接未编码的 key=value，末尾直接追加商户密钥。对 UTF-8 字节计算 MD5，取小写十六进制。发送时再对表单编码。以下 Python 示例从环境变量读取商户配置，生成跳转地址，不自动发送请求。

```python
import hashlib, os, secrets, urllib.parse
p = dict(pid=os.environ["PID"], type="wxpay", out_trade_no=secrets.token_hex(12),
         name="账户充值", money="10.00", notify_url=os.environ["NOTIFY_URL"],
         return_url=os.environ["RETURN_URL"])
raw = "&".join(f"{k}={p[k]}" for k in sorted(p) if p[k])
p["sign"] = hashlib.md5((raw + os.environ["KEY"]).encode()).hexdigest()
p["sign_type"] = "MD5"
print(os.environ["PUBLIC_URL"].rstrip("/") + "/submit.php?" + urllib.parse.urlencode(p))
```

网关确认付款后以 GET 通知 notify_url，字段为 pid、trade_no、out_trade_no、type、name、money、trade_status=TRADE_SUCCESS、可选 param 和签名。商户应验签、主动查单比对商户身份、双方单号、金额和支付状态，幂等完成业务处理后返回 HTTP 2xx 和纯文本 `success`。通知不跟随重定向，不访问内网，失败后退避重试，间隔最长一小时。回调可能重复。返回商户的链接只在已付款时提供，浏览器跳转不作为履约凭证。TokenRouter 只有 COMPLETED 表示已完成入账。

## 金额和异常订单

- 仅支持人民币，商户金额是商品本金，必须为正、最多两位小数且为商品单价的整数倍。费用按整单向上取整到分后与最低费用取较大值。商户提交 10.00 元，费率 6% 时，只接受上游 10.00 或 10.60 元。以最终建单金额冻结实付额。若收取费用，付款人承担 0.60 元，回调与查单仍返回 10.00 元。二维码提取失败时使用 payurl。
- 渠道、商品及单价在进程内缓存一分钟，刷新失败优先使用上次数据。批量报价与建单均实时核验。按 UTC+8 建单日预占实付额度，包含待付及过期未关闭订单。仅在确认尚未建单或店铺明确拒绝渠道时回退。最终超限不发布支付地址。
- 两种店铺共用 shopApi。后台按已保存的店铺地址和上游交易号查单，返回交易号须匹配。付款金额必须精确等于冻结实付额。只有上游省略金额时才使用保存的上游建单确认金额。15 分钟后收银台停止展示支付入口，后台仍每 10 分钟核查迟到付款。
- 管理端展示最近 100 单和当天建单统计，可主动查单或重发已付通知。待核实订单不要换号重下。缺少上游交易号或可信建单金额时无法自动确认，需在店铺核对交易记录并走业务侧人工对账。禁止通过浏览器参数或手工伪造通知确认支付。
