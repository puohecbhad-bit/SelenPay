import { useEffect, useState, type FormEvent } from 'react'
import { ArrowRight, BookOpen, CodeXml, Layers, Radio } from 'lucide-react'
import { api } from './api'
import { Brand, CharacterMoon, CopyValue } from './ui'
import Cap from './Cap'
import './public.css'

const path = location.pathname.replace(/\/+$/, '')
const titles: Record<string, string> = {
  '/login': '登录', '/register': '注册账户', '/verify': '验证邮箱',
  '/forgot': '找回密码', '/reset': '重置密码', '/docs': '接入文档',
}

function Home() {
  return <>
    <section className="landing">
      <div className="landing-text">
        <h1>多平台收款，<br />接入易支付。</h1>
        <p>将数字发或 CatFK 店铺接入易支付 V1 应用。<br />统一管理微信与支付宝订单，跟踪每一次支付回调。</p>
        <div className="row">
          <a className="btn primary" href="/register">开始接入 <ArrowRight /></a>
          <a className="btn" href="/docs"><BookOpen />接入文档</a>
        </div>
      </div>
      <CharacterMoon />
    </section>
    <section className="landing-features">
      <article><CodeXml /><h2>易支付 V1</h2><p>支持页面跳转和原生下单，保留现有商户端的接入方式。</p></article>
      <article><Layers /><h2>多店铺管理</h2><p>按应用绑定店铺，设置优先级与限额。费率按平台和支付渠道自动匹配。</p></article>
      <article><Radio /><h2>支付通知追踪</h2><p>查看回调耗时与失败原因，主动查单或重发已付款通知。</p></article>
    </section>
  </>
}

function Auth() {
  const [step, setStep] = useState({ path, email: new URLSearchParams(location.search).get('email') || '', msg: '' })
  return <AuthForm key={step.path} {...step} advance={(url, email, msg) => {
    history.replaceState(null, '', url)
    document.title = `${titles[url]} · SelenPay Cloud`
    setStep({ path: url, email, msg })
  }} />
}

function AuthForm({ path, email: address, msg, advance }: {
  path: string; email: string; msg: string; advance: (url: string, email: string, msg: string) => void
}) {
  const register = path === '/register'
  const forgot = path === '/forgot'
  const login = path === '/login'
  const needsCode = path === '/verify' || path === '/reset'
  const [emailEnabled, setEmailEnabled] = useState<boolean>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [token, setToken] = useState('')
  const [attempt, setAttempt] = useState(0)
  const params = new URLSearchParams(location.search)
  useEffect(() => {
    if (register || forgot) {
      api('/cloud/config').then(config => setEmailEnabled(config.email_enabled))
        .catch(error => setError(error.message))
    }
  }, [register, forgot])
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy || !token || (register && !emailEnabled)) return
    const form = new FormData(event.currentTarget)
    const email = String(form.get('email')).trim()
    const code = needsCode ? String(form.get('code') || '').trim() : undefined
    const password = String(form.get('password') || '')
    if (needsCode && !code) {
      setError('请输入邮件中的验证码')
      return
    }
    if ((register || path === '/reset') && ([...password].length < 12 || new TextEncoder().encode(password).length > 72)) {
      setError('密码至少 12 个字符，最多 72 字节')
      return
    }
    setError('')
    setBusy(true)
    setToken('')
    try {
      const result = await api(`/cloud${path}`, {
        email, password: password || undefined, code: code || undefined, cap_token: token,
      })
      if (login) {
        location.replace('/dashboard')
        return
      }
      const url = forgot ? '/reset' : register ? '/verify' : '/login'
      advance(url, email, result.msg)
    } catch (error) {
      setToken('')
      setAttempt(previous => previous + 1)
      setError((error as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const waiting = (register || forgot) && emailEnabled === undefined
  return <section className="card auth stack">
    <h1>{titles[path]}</h1>
    {msg && !error && <p role="status">{msg}</p>}
    {waiting ? error ? <a href={path}>重试</a> : <span>加载中…</span>
      : register && !emailEnabled ? <p>邮件服务未开启，暂时无法注册。请稍后再试。</p>
      : forgot && !emailEnabled ? <p>邮件服务未开启，请联系管理员协助找回账户。</p>
      : <form onSubmit={submit} className="stack">
        <label>邮箱<input required type="email" name="email" defaultValue={address} autoComplete="email" placeholder="name@example.com" /></label>
        {!forgot && path !== '/verify' && <label>{path === '/reset' ? '新密码' : '密码'}
          <input required type="password" name="password" minLength={12} autoComplete={login ? 'current-password' : 'new-password'} placeholder="至少 12 个字符" />
        </label>}
        {register && <small>提交后，请使用发送到该邮箱的验证码完成注册。</small>}
        {needsCode && <label>
          {path === '/verify' ? '邮箱验证码' : '重置码'}
          <input name="code" required pattern=".*\S.*" autoComplete="one-time-code" defaultValue={params.get('code') || ''} />
        </label>}
        <Cap key={attempt} onToken={setToken} />
        <button className="btn primary" disabled={busy || !token}>{busy ? '提交中…' : forgot ? '发送重置码' : titles[path]} <ArrowRight /></button>
      </form>}
    {error && <p role="alert">{error}</p>}
    <div className="sp-between">
      {login ? <><a href="/register">注册账户</a><a href="/forgot">忘记密码？</a></>
        : <a href="/login">返回登录</a>}
      {register && emailEnabled && <a href="/verify">已有验证码</a>}
      {forgot && <a href="/reset">已有重置码</a>}
      {path === '/verify' && <a href="/register">重新注册</a>}
      {path === '/reset' && <a href="/forgot">重新获取重置码</a>}
    </div>
  </section>
}

const sample = `import hashlib, os, secrets, urllib.parse

params = dict(pid=os.environ["PID"], type="wxpay",
              out_trade_no=secrets.token_hex(12),
              name="账户充值", money="10.00",
              notify_url=os.environ["NOTIFY_URL"],
              return_url=os.environ["RETURN_URL"])
raw = "&".join(f"{key}={params[key]}" for key in sorted(params)
               if key not in ("sign", "sign_type") and params[key])
params["sign"] = hashlib.md5((raw + os.environ["KEY"]).encode("utf-8")).hexdigest()
params["sign_type"] = "MD5"
print(os.environ["PUBLIC_URL"].rstrip("/") + "/submit.php?" + urllib.parse.urlencode(params))`

function Docs() {
  return <article className="docs stack">
    <h1>易支付 V1 接入文档</h1>
    <nav className="row"><a href="#start">配置</a><a href="#api">接口</a><a href="#sign">签名</a><a href="#notify">回调</a><a href="#amount">金额与对账</a></nav>
    <section id="start" className="card stack">
      <h2>01　连接店铺和应用</h2>
      <CopyValue label="网关地址 · PUBLIC_URL" value={location.origin} />
      <ol>
        <li>在<a href="/dashboard/shops">店铺管理</a>新建店铺，选择数字发（<code>https://www.shuzifa.com/shopApi</code>）或 CatFK（<code>https://catfk.com/shopApi</code>）。已有店铺不能更换平台，Token 不能跨平台使用。</li>
        <li>如需创建商品，点击“商家中心”，在官方页面登录并创建商品。若窗口内无法登录，请在新标签打开。SelenPay 不读取官方页面的登录信息。</li>
        <li>返回配置，填写同平台的完整 <code>/item/商品ID</code> 链接或商品 ID，点击“自动检测”即可查看报价，无需店铺 Token。也可直接手动配置。</li>
        <li>免 Token 模式只查询支付宝 PC（1）、微信 Native（4）和微信 JSPay（5）的报价。获得报价不代表店铺已开通该渠道。请在商家中心确认后，为每个渠道分别建店。选择渠道后会自动显示平台费率和每单最低费用。</li>
        <li>如需查询店铺已开通的渠道，可在“高级设置”填写对应平台的店铺 Token。编辑时留空保留原 Token，勾选“保存时清除已存 Token”并保存即可改用免 Token 模式。</li>
        <li>在<a href="/dashboard/apps">应用管理</a>添加回调与返回域名，按提示配置 DNS TXT 并验证。绑定店铺、选择支付方式，保存 PID 和仅显示一次的 KEY。密钥只保存在服务端。</li>
        <li>TokenRouter 选择 EasyPay，apiBase 填网关地址，pid 和 pkey 填应用凭据。业务站点通知路径为 <code>/api/v1/payment/webhook/easypay</code>，返回路径为 <code>/payment/result</code>。关闭重复手续费和退款，推荐页面跳转模式。</li>
      </ol>
      <p>重置后旧密钥立即失效，后续通知使用新密钥。停用应用会阻止新下单，历史订单仍可对账和通知。停用店铺不影响历史查单。</p>
    </section>
    <section id="api" className="card stack">
      <h2>02　下单与查询</h2>
      <p>使用 UTF-8 和 <code>application/x-www-form-urlencoded</code>。JSON 成功返回 code=1，业务错误返回 code=-1。查询建议用 POST，避免密钥进入网址和日志。</p>
      <div className="table-wrap"><table><thead><tr><th>路径</th><th>方法</th><th>参数与结果</th></tr></thead>
        <tbody>
          <tr><td>/submit.php</td><td>GET / POST</td><td>签名下单，303 跳转收银台</td></tr>
          <tr><td>/mapi.php</td><td>POST</td><td>签名下单，返回 JSON</td></tr>
          <tr><td>/api.php?act=order</td><td>GET / POST</td><td>pid、key、out_trade_no 或 trade_no，status=1 已付</td></tr>
          <tr><td>/api.php?act=orders</td><td>GET / POST</td><td>pid、key、page 从 1 开始，limit 默认 20，最多 50</td></tr>
          <tr><td>/api.php?act=query</td><td>GET / POST</td><td>pid、key，返回 pid、active、orders</td></tr>
        </tbody></table></div>
      <p>下单填写 pid、type（wxpay 或 alipay）、out_trade_no、notify_url、name、money、sign、sign_type=MD5。可选 return_url、clientip、device、param。通知及返回地址须为已验证域名的 HTTPS 地址。固定模式会以应用配置覆盖请求地址。</p>
      <p>商户订单号限 1–128 个 ASCII 字母、数字及字符 <code>_.:-</code>。同一 PID 和订单号重试时，金额、名称、方式、通知、跳转地址及附加参数须一致。</p>
      <p>原生下单返回 code、msg、trade_no、payurl、qrcode、money、fee、pay_amount。缺少二维码时使用 payurl，付款前展示实付金额。网关不提供钱包、结算、提现、退款或上游关单。</p>
    </section>
    <section id="sign" className="card stack">
      <h2>03　生成签名</h2>
      <p>跳过 sign、sign_type 和空值，按字段名 ASCII 升序将未编码的 key=value 用 &amp; 连接，末尾直接追加 KEY。对 UTF-8 字节计算 MD5，取小写十六进制，最后再编码表单。</p>
      <p>以下 Python 示例从服务端环境变量读取配置，只生成跳转地址。</p>
      <pre><code>{sample}</code></pre>
    </section>
    <section id="notify" className="card stack">
      <h2>04　处理异步通知</h2>
      <p>支付确认后，网关以 GET 请求 notify_url，携带 pid、trade_no、out_trade_no、type、name、money、trade_status=TRADE_SUCCESS、可选 param 和签名。</p>
      <p>先验签，再主动查单，比对商户、双方订单号、金额和支付状态。幂等完成业务后返回 HTTP 2xx 和纯文本 <code>success</code>。不要凭浏览器跳转发货。TokenRouter 以 COMPLETED 为入账依据。</p>
      <p>通知不访问内网，不跟随重定向。失败将退避重试，间隔最长一小时，可能重复送达。可在<a href="/dashboard/webhooks">回调日志</a>核对结果。</p>
    </section>
    <section id="amount" className="card stack">
      <h2>05　金额与异常订单</h2>
      <p>数字发所有渠道的预设费率为 6%，每单最低 ¥0.10。CatFK 支付宝为 1.8%，微信 Native 和微信 JSPay 均为 2.8%，每单最低 ¥0.00。</p>
      <p>新店铺自动采用平台费率。旧店铺的费率或每单最低费用与预设不同时，默认保留原值。勾选“恢复平台费率”或切换支付渠道，保存后采用对应的平台预设。</p>
      <p>本金为正数人民币，最多两位小数，须为商品单价的整数倍。费用按整单向上取整到分，并与每单最低费用取较大值。例如数字发按预设费率收取 ¥10.00 本金时，手续费为 ¥0.60，上游只接受 ¥10.00 或 ¥10.60。以建单实付额为准，回调与查单仍返回本金。</p>
      <p>CatFK 根据店铺保证金确定单笔本金上限。可在店铺配置中填写 CatFK 后台显示的最高可收本金，请勿直接填写保证金金额。单笔本金可等于上限，手续费不计入。留空或填 0 由平台判定。数字发无需保证金。</p>
      <p>单笔实付限额和每日累计实付限额均包含手续费。填 0 表示网关不额外限制，平台规则仍然适用。</p>
      <p>按 UTC+8 建单日预占实付额度，包含待付与过期未关闭订单。收银台 15 分钟后停止展示支付入口，后台仍每 10 分钟核查迟到付款。</p>
      <p>待核实订单请勿换号重下。缺少上游交易号或可信建单金额时，请在店铺核对并人工对账，切勿伪造通知。</p>
    </section>
  </article>
}

export default function Public() {
  useEffect(() => {
    document.title = `${titles[path] || '数字发与 CatFK 收款网关'} · SelenPay Cloud`
  }, [])
  return <div className="public">
    <header className="sp-between"><Brand /><nav className="row">
      <a href="/docs">文档</a>
      <a className="btn" href={path === '/login' ? '/register' : '/login'}>{path === '/login' ? '注册' : '登录'}</a>
    </nav></header>
    <main>{!path ? <Home /> : path === '/docs' ? <Docs /> : titles[path] ? <div className="auth-layout"><CharacterMoon /><Auth /></div>
      : <div className="sp-center">页面不存在<a href="/">返回首页</a></div>}</main>
    <footer className="sp-between muted"><span>SelenPay Cloud</span><a href="/dashboard">控制台 <ArrowRight /></a></footer>
  </div>
}
