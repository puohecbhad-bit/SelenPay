# SelenPay Cloud

## 界面约定

用户指定 Notion 风格的纯黑界面和字符月亮。页面背景为 #000，文字、状态、按钮和分隔线用黑白灰，使用小圆角、细线和充足留白。避免彩色渐变、霓虹光晕、光圈和星环。首页、注册登录、控制台概览、收银台及管理员入口都应复用 web/assets/moon.js 的 selen-moon 组件和 moon-albedo.webp 月面贴图。保留减少动态效果偏好，窄屏不能遮挡正文或操作。

## 验收

先在 frontend 运行 npm ci、npm run typecheck 和 npm run build，再运行 Go 测试和构建。二进制内嵌 cloudstatic 资源。使用临时数据库验证桌面与手机页面、字符月亮加载和表单交互。不要在正式环境生成测试订单或账户。
