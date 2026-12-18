# SelenPay Cloud

基于社区版 6191aff 的内部修改版。新增独立用户工作空间、店铺隔离、回调日志和在线订阅。公开仓库与本目录独立维护。

支持数字发和 CatFK 两种店铺的支付网关。对接易支付 V1 的页面支付、API 支付、查单和签名通知，支持微信和支付宝。网关管理支付状态，业务系统负责充值、发货及账本。支持独立收银台、多商户管理、店铺路由、主动查单和通知重试。

**许可速览**　个人和企业可以免费部署自己的支付接入与回调中间件，为自有业务连接数字发、CatFK 或相关支付渠道。SelenPay Cloud 不提供结算、分账、提现、资金托管或代收服务。转售、收费代部署、商业支付平台及白标交付需要另行获得[商业授权](licenses/COMMERCIAL.md)。

**服务定位**　SelenPay Cloud 由个人独立运营，是支付接入与回调中间件。SelenPay Cloud 与数字发、云猫寄售（CatFK）不存在隶属、代理、合作、授权、官方运营或背书关系，仅提供对这些第三方店铺接口的技术接入中间件。运营方个人不具备且不提供结算、分账、提现、资金托管或代收资质，资金不经过 SelenPay Cloud。商户款项直接由商户配置的数字发、CatFK 或相关渠道按其规则处理。AI Gateway 是商户业务系统，负责余额、额度、发货和履约。支持与隐私请求请联系 `support@selenpay.selenapi.com`。

## 启动

使用本目录的 Cloud 版本。准备一个独立的 HTTPS 域名和 Docker Compose，在项目目录执行以下命令，把域名换成实际地址。

```sh
umask 077
printf 'PUBLIC_URL=https://pay.example.com\nADMIN_TOKEN=%s\nCLOUD_VAULT_KEY=%s\n' "$(openssl rand -hex 32)" "$(openssl rand -hex 32)" > .env
docker compose up -d --build
```

以上命令用于首次部署。已有配置时请保留原文件。将域名反代到本机 8080 端口，限制管理路径只允许可信网络访问。在 `/admin` 使用生成的令牌登录，用户通过邮箱验证后注册 Free 账号，在「套餐与用量」中购买 30 天套餐。历史兑换码入口仅用于兼容旧用户。请在用户控制台管理云端店铺与应用。旧管理端的商户和店铺只供旧版订单使用。本地试用默认在命名卷中使用 SQLite。生产环境建议在首次启动前通过 `.env` 的 `DATABASE_URL` 指定独立 PostgreSQL 数据库。请先使用测试订单核对实付金额、查单结果和回调，再接入真实业务。

## 文档

- [运维与验收](docs/cloud.md)

- [部署、接口、金额和异常处理](docs/gateway.md)
- [社区许可全文](LICENSE)
- [商业授权申请](licenses/COMMERCIAL.md)

## 许可与来源

SelenPay 和数字发支付模块采用社区许可与商业许可双轨授权，源代码公开，商业使用受社区许可约束。数字发客户端和适配逻辑源自 iroha-new-api 数字发扩展及 TokenRouter 支付模块。第三方依赖和资源保留各自许可，参见 [TokenRouter 许可原文](licenses/TokenRouter.LICENSE)。

Cloud 版本不提供源码下载。保留原有版权与第三方许可。

文字月亮使用项目首页的月面反照率贴图，原始月面数据来自 NASA Scientific Visualization Studio 的 LRO CGI Moon Kit。页面在本地将月面亮度转换为等宽字符，启用系统的减少动态效果设置时保持静止。
