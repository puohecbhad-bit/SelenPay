# SelenPay

独立运行的数字发支付网关。对接易支付 V1 的页面支付、API 支付、查单和签名通知，支持微信和支付宝。网关管理支付状态，业务系统负责充值、发货及账本。支持独立收银台、多商户管理、店铺路由、主动查单和通知重试。

**许可速览**　个人和企业可以免费部署，为自己的商品和服务收款。转售、收费代部署、商业支付平台及白标交付需要另行获得[商业授权](licenses/COMMERCIAL.md)。

## 启动

从 [Releases](https://github.com/puohecbhad-bit/SelenPay/releases) 下载并解压源码包，或克隆仓库。准备一个独立的 HTTPS 域名和 Docker Compose，在项目目录执行以下命令，把域名换成实际地址。

```sh
umask 077
printf 'PUBLIC_URL=https://pay.example.com\nADMIN_TOKEN=%s\n' "$(openssl rand -hex 32)" > .env
docker compose up -d --build
```

以上命令用于首次部署。已有配置时请保留原文件。将域名反代到本机 8080 端口，限制管理路径只允许可信网络访问。在 `/admin` 使用生成的令牌登录，新增店铺并探测，随后新增商户并保存仅显示一次的密钥。本地试用默认在命名卷中使用 SQLite。生产环境建议在首次启动前通过 `.env` 的 `DATABASE_URL` 指定独立 PostgreSQL 数据库。请先使用测试订单核对实付金额、查单结果和回调，再接入真实业务。

## 文档

- [部署、接口、金额和异常处理](docs/gateway.md)
- [社区许可全文](LICENSE)
- [商业授权申请](licenses/COMMERCIAL.md)

## 许可与来源

SelenPay 和数字发支付模块采用社区许可与商业许可双轨授权，源代码公开，商业使用受社区许可约束。数字发客户端和适配逻辑源自 iroha-new-api 数字发扩展及 TokenRouter 支付模块。第三方依赖和资源保留各自许可，参见 [TokenRouter 许可原文](licenses/TokenRouter.LICENSE)。

两个页面的源码链接指向 `/selenpay.zip`，提供构建时嵌入的本模块源码、依赖清单和部署文件，不读取运行目录。新增构建输入时同步更新 `source.go` 和 `.dockerignore`。

文字月亮使用项目首页的月面反照率贴图，原始月面数据来自 NASA Scientific Visualization Studio 的 LRO CGI Moon Kit。页面在本地将月面亮度转换为等宽字符，启用系统的减少动态效果设置时保持静止。
