import { useEffect, useState, type CSSProperties, type FormEvent } from 'react'
import {
  ArrowRight, BookOpen, Bot, ChevronDown, CodeXml, Crown, Gem, Home as HomeIcon,
  Info, Layers, Radio, Rocket, ShieldCheck, Sparkles, Tag, User,
} from 'lucide-react'
import { api } from './api'
import { AgentGuideDialog, originFromEvent, type ModalOrigin } from './AgentGuide'
import { ToastHost, useTheme } from './theme'
import { Brand, CharacterMoon, CopyValue, SiteFooter, Starfield, SupportEmail, ThemeToggle } from './ui'
import Cap from './Cap'
import { Legal, policyVersion, Reader } from './Legal'
import { paymentExample } from './paymentExample'
import './public.css'

const titles: Record<string, string> = {
  '/login': '登录', '/register': '注册账户', '/verify': '验证邮箱',
  '/forgot': '找回密码', '/reset': '重置密码', '/docs': '接入文档',
  '/terms': '服务条款', '/privacy': '隐私政策',
}

const demoTabs = [
  {
    id: 'rest',
    label: 'REST JSON',
    code: `POST /api/v1/payments
Authorization: Bearer <PID>:<KEY>

{
  "out_trade_no": "order-20261223-001",
  "type": "wxpay",
  "money": "10.00",
  "name": "账户充值",
  "notify_url": "https://merchant.example/notify"
}

// 200 OK -> { pay_url, qr_image_url, trade_no, pay_amount }`,
  },
  {
    id: 'epay',
    label: '易支付 V1',
    code: `POST /mapi.php  (application/x-www-form-urlencoded)

pid=966185786
&type=wxpay
&out_trade_no=order-20261223-001
&notify_url=https://merchant.example/notify
&name=账户充值
&money=10.00
&sign=<md5_sign>&sign_type=MD5`,
  },
  {
    id: 'route',
    label: '多渠道自动分流',
    code: `App [wxpay, alipay]
 └─ Shop A (Priority 1, Channels: [1, 4, 5])
     ├─ alipay -> 支付宝 PC (渠道 1)
     └─ wxpay  -> 微信 Native (渠道 4)
                  └─ 若渠道未开通/报价失败
                     └─ 自动回退 微信 JSPay (渠道 5)`,
  },
] as const

const landingPlans = [
  {
    id: 'free', name: 'Free', price: '免费',
    icon: User, quota: '30 单 / 月', apps: '1 个', shops: '1 家', logs: '3 天', featured: false,
  },
  {
    id: 'starter', name: 'Starter', price: '¥10 / 30天',
    icon: Rocket, quota: '1,000 单 / 月', apps: '3 个', shops: '2 家', logs: '7 天', featured: true,
  },
  {
    id: 'pro', name: 'Pro', price: '¥30 / 30天',
    icon: Gem, quota: '10,000 单 / 月', apps: '10 个', shops: '10 家', logs: '30 天', featured: false,
  },
  {
    id: 'business', name: 'Business', price: '¥99 / 30天',
    icon: Crown, quota: '50,000 单 / 月', apps: '50 个', shops: '30 家', logs: '90 天', featured: false,
  },
] as const

function Home() {
  const [tab, setTab] = useState<(typeof demoTabs)[number]['id']>('rest')
  const [activeBoard, setActiveBoard] = useState<'index' | 'intro' | 'price' | 'about'>('index')
  const [agentOrigin, setAgentOrigin] = useState<ModalOrigin | null>(null)

  useEffect(() => {
    if (typeof window === 'undefined' || !('IntersectionObserver' in window)) return
    const revealEls = document.querySelectorAll('.sf-reveal')
    const revealObs = new IntersectionObserver(entries => {
      for (const entry of entries) {
        if (entry.isIntersecting) {
          entry.target.classList.add('in')
          revealObs.unobserve(entry.target)
        }
      }
    }, { threshold: 0.12 })
    revealEls.forEach(el => revealObs.observe(el))

    const boardIds = ['index', 'intro', 'price', 'about'] as const
    const onScroll = () => {
      if (window.innerWidth > 960) {
        const idx = Math.min(boardIds.length - 1, Math.max(0, Math.round(window.scrollY / Math.max(1, window.innerHeight))))
        setActiveBoard(boardIds[idx])
        return
      }
      const y = window.scrollY + window.innerHeight * 0.35
      let current: (typeof boardIds)[number] = 'index'
      for (const id of boardIds) {
        const el = document.getElementById(id)
        if (el && el.offsetTop <= y) current = id
      }
      setActiveBoard(current)
    }
    if (location.hash) {
      const targetId = location.hash.slice(1) as (typeof boardIds)[number]
      const idx = boardIds.indexOf(targetId)
      if (idx > 0) {
        if (window.innerWidth > 960) window.scrollTo({ top: idx * window.innerHeight })
        else document.getElementById(targetId)?.scrollIntoView()
        onScroll()
      }
    }
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => {
      revealObs.disconnect()
      window.removeEventListener('scroll', onScroll)
    }
  }, [])

  const scrollToBoard = (id: 'index' | 'intro' | 'price' | 'about') => (event: React.MouseEvent<HTMLAnchorElement>) => {
    event.preventDefault()
    const order = { index: 0, intro: 1, price: 2, about: 3 }
    if (window.innerWidth > 960) {
      window.scrollTo({ top: order[id] * window.innerHeight, behavior: 'smooth' })
    } else if (id === 'index') {
      window.scrollTo({ top: 0, behavior: 'smooth' })
    } else {
      document.getElementById(id)?.scrollIntoView({ behavior: 'smooth' })
    }
  }

  const activeDemo = demoTabs.find(item => item.id === tab) ?? demoTabs[0]

  return <div className="sf-landing">
    <section id="index" className="sf-board sf-board-index">
      <Starfield density={140} />
      <div className="sf-tabs-row">
        <div className="sf-tabs-group">
          <a href="#index" onClick={scrollToBoard('index')} className={`sf-tab${activeBoard === 'index' ? ' active' : ''}`}><HomeIcon size={15} /><span>首页</span></a>
          <a href="#intro" onClick={scrollToBoard('intro')} className={`sf-tab${activeBoard === 'intro' ? ' active' : ''}`}><Layers size={15} /><span>特性</span></a>
          <a href="#price" onClick={scrollToBoard('price')} className={`sf-tab${activeBoard === 'price' ? ' active' : ''}`}><Tag size={15} /><span>定价</span></a>
          <a href="#about" onClick={scrollToBoard('about')} className={`sf-tab${activeBoard === 'about' ? ' active' : ''}`}><Info size={15} /><span>关于</span></a>
        </div>
        <div className="sf-tabs-actions">
          <a href="/docs">接入文档</a>
          <a href="/login">登录</a>
          <a href="/dashboard" className="sf-tab-cta">管理面板</a>
        </div>
      </div>

      <div className="sf-hero-grid">
        <div>
          <div className="sf-eyebrow"><Sparkles size={14} /> 易支付 V1 · REST JSON · 多渠道分流</div>
          <h1 className="sf-bigtext">SELENPAY CLOUD</h1>
          <h2 className="sf-slogan">支付接入中间件，连接易支付。</h2>
          <p className="sf-sub">
            连接数字发 / CatFK 店铺，提供双协议建单、多渠道分流与异步回调追踪，不经手商户资金。
          </p>
          <div className="sf-actions">
            <a href="/register" className="sf-pill-btn solid">注册账号 <ArrowRight size={17} /></a>
            <a href="/dashboard" className="sf-pill-btn">管理面板</a>
            <button type="button" className="sf-pill-btn"
              onClick={e => setAgentOrigin(originFromEvent(e) ?? { x: window.innerWidth / 2, y: window.innerHeight / 2 })}>
              <Bot size={16} /> Agent 接入
            </button>
            <a href="/docs" className="sf-pill-btn"><BookOpen size={16} /> 接入文档</a>
          </div>
        </div>
        <div className="sf-hero-moon">
          <CharacterMoon />
        </div>
      </div>
      <a className="sf-float-down" href="#intro" onClick={scrollToBoard('intro')} aria-label="向下查看特性">
        <ChevronDown size={28} />
      </a>
    </section>

    <section id="intro" className="sf-board sf-board-intro">
      <a href="#intro" onClick={scrollToBoard('intro')} className="sf-tab"><Layers size={15} /><span>特性</span></a>
      <div className="sf-intro-grid">
        <div>
          <h2 className="sf-board-heading">为什么选择 SelenPay Cloud？</h2>
          <div className="sf-feature-list">
            <article className="sf-feature-item sf-reveal" style={{ '--delay': '0ms' } as CSSProperties}>
              <div className="sf-feature-icon"><CodeXml size={20} /></div>
              <div>
                <h3>易支付 V1 &amp; REST JSON 双协议</h3>
                <p>兼容 submit / mapi / api 签名，同时支持 REST 支付链接与二维码直出。</p>
              </div>
            </article>
            <article className="sf-feature-item sf-reveal" style={{ '--delay': '90ms' } as CSSProperties}>
              <div className="sf-feature-icon"><Layers size={20} /></div>
              <div>
                <h3>单店多渠道与自动分流</h3>
                <p>同一商品可同时启用支付宝 PC、微信 Native 与 JSPay，按优先级与限额自动路由。</p>
              </div>
            </article>
            <article className="sf-feature-item sf-reveal" style={{ '--delay': '180ms' } as CSSProperties}>
              <div className="sf-feature-icon"><Radio size={20} /></div>
              <div>
                <h3>可追踪回调与每日签到</h3>
                <p>记录每次通知耗时与原因，支持主动查单重发；每日签到随机 +1~10 单额度。</p>
              </div>
            </article>
          </div>
        </div>
        <div className="sf-demo-card sf-reveal" style={{ '--delay': '120ms' } as CSSProperties}>
          <div className="sf-demo-bar">
            <div className="sf-dots"><i /><i /><i /></div>
            <div className="sf-demo-tabs" role="tablist" aria-label="协议示例">
              {demoTabs.map(item => <button key={item.id} type="button" role="tab"
                aria-selected={tab === item.id} onClick={() => setTab(item.id)}>{item.label}</button>)}
            </div>
          </div>
          <div className="sf-demo-body">
            <pre><code>{activeDemo.code}</code></pre>
            <div className="sf-demo-steps">
              <div><b>1. 免 Token 探测</b>一键获取渠道报价</div>
              <div><b>2. 金额核验</b>实时比对建单实付</div>
              <div><b>3. 指数退避回调</b>自动重试 12 次</div>
            </div>
          </div>
        </div>
      </div>
      <a className="sf-float-down" href="#price" onClick={scrollToBoard('price')} aria-label="向下查看套餐定价">
        <ChevronDown size={28} />
      </a>
    </section>

    <section id="price" className="sf-board sf-board-price">
      <a href="#price" onClick={scrollToBoard('price')} className="sf-tab"><Tag size={15} /><span>定价</span></a>
      <div className="sf-price-wrap">
        <h2 className="sf-board-heading">套餐配额</h2>
        <p className="sf-price-sub">按自然月统计已确认订单，不自动续费；每日签到随机 +1~10 单。</p>
        <div className="sf-plans">
          {landingPlans.map((plan, idx) => {
            const Icon = plan.icon
            return <div key={plan.id}
              className={`sf-plan sf-reveal${plan.featured ? ' featured' : ''}`}
              style={{ '--delay': `${idx * 80}ms` } as CSSProperties}>
              <div className="sf-level">
                <div className="sf-level-icon"><Icon size={28} /></div>
                <span>{plan.name}</span>
              </div>
              <div className="sf-quota">
                <div className="sf-quota-item"><span>月订单额度</span><b>{plan.quota}</b></div>
                <div className="sf-quota-item"><span>应用上限</span><b>{plan.apps}</b></div>
                <div className="sf-quota-item"><span>店铺上限</span><b>{plan.shops}</b></div>
                <div className="sf-quota-item"><span>回调日志</span><b>{plan.logs}</b></div>
                <div className="sf-quota-item"><span>每日签到</span><b>随机 +1~10 单</b></div>
              </div>
              <a href={plan.id === 'free' ? '/register' : '/dashboard/billing'} className="sf-price-cta">
                {plan.price} <ArrowRight size={15} />
              </a>
            </div>
          })}
        </div>
      </div>
      <a className="sf-float-down" href="#about" onClick={scrollToBoard('about')} aria-label="向下查看关于与声明">
        <ChevronDown size={28} />
      </a>
    </section>

    <section id="about" className="sf-board sf-board-about">
      <a href="#about" onClick={scrollToBoard('about')} className="sf-tab"><Info size={15} /><span>关于</span></a>
      <Starfield density={300} />
      <div className="sf-about-inner">
        <h2 className="sf-board-heading">关于 SelenPay Cloud</h2>
        <div className="sf-notice-card sf-reveal">
          <div className="row" style={{ marginBottom: 10, color: '#7fe7c4', fontWeight: 600 }}>
            <ShieldCheck size={18} /> 独立运营与技术边界声明
          </div>
          由个人独立运营。SelenPay Cloud 与数字发、云猫寄售（CatFK）不存在隶属、代理、合作、授权、官方运营或背书关系，仅提供对这些第三方店铺接口的技术接入中间件。运营方不具备且不提供结算、分账、提现、资金托管或代收资质，资金不经过 SelenPay Cloud。
        </div>
        <div className="sf-about-links sf-reveal" style={{ '--delay': '90ms' } as CSSProperties}>
          <a href="/register">立即注册</a>
          <a href="/login">登录控制台</a>
          <a href="/docs">接入文档</a>
          <a href="/terms">服务条款</a>
          <a href="/privacy">隐私政策</a>
        </div>
        <div style={{ color: 'rgba(255,255,255,0.58)', fontSize: 13.5 }}>
          技术支持与交易核查：<SupportEmail />
        </div>
      </div>
    </section>
    {agentOrigin && <AgentGuideDialog origin={agentOrigin} close={() => setAgentOrigin(null)} />}
  </div>
}

function Auth({ initialPath }: { initialPath: string }) {
  const [step, setStep] = useState({
    path: initialPath,
    email: typeof window !== 'undefined' ? new URLSearchParams(location.search).get('email') || '' : '',
    msg: '',
  })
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
  const [agreed, setAgreed] = useState(false)
  const [readPrivacy, setReadPrivacy] = useState(false)
  const consentMissing = register && (!agreed || !readPrivacy)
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
    if (busy || !token || consentMissing || (register && !emailEnabled)) return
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
        ...(register && { terms_version: policyVersion, privacy_version: policyVersion }),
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
        <label>邮箱<input required type="email" name="email" defaultValue={address} autoComplete="email" placeholder="请输入邮箱地址" /></label>
        {!forgot && path !== '/verify' && <label>{path === '/reset' ? '新密码' : '密码'}
          <input required type="password" name="password" minLength={12} autoComplete={login ? 'current-password' : 'new-password'} placeholder="至少 12 个字符" />
        </label>}
        {register && <div className="consent">
          <small>提交后，请使用发到该邮箱的验证码完成注册。</small>
          <label><input type="checkbox" name="terms" required checked={agreed}
            onChange={event => setAgreed(event.target.checked)} />
            <span>我已阅读并同意<a href="/terms" target="_blank" rel="noopener noreferrer">《服务条款》</a></span>
          </label>
          <label><input type="checkbox" name="privacy" required checked={readPrivacy}
            onChange={event => setReadPrivacy(event.target.checked)} />
            <span>我已阅读<a href="/privacy" target="_blank" rel="noopener noreferrer">《隐私政策》</a></span>
          </label>
          <small>以上均为 {policyVersion} 版，链接在新标签页打开。</small>
        </div>}
        {needsCode && <label>
          {path === '/verify' ? '邮箱验证码' : '重置码'}
          <input name="code" required pattern=".*\S.*" autoComplete="one-time-code" defaultValue={params.get('code') || ''} />
        </label>}
        <Cap key={attempt} onToken={setToken} />
        <button className="btn primary" disabled={busy || !token || consentMissing}>{busy ? '提交中…' : forgot ? '发送重置码' : titles[path]} <ArrowRight /></button>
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

function Example() {
  const [feedback, setFeedback] = useState('')
  return <>
    <div className="sp-between">
      <strong>merchant.py · Python 3.10+</strong>
      <a className="btn primary" href="/docs/merchant.py" download="merchant.py">下载 merchant.py</a>
      <button type="button" className="btn" onClick={async () => {
        try {
          await navigator.clipboard.writeText(paymentExample)
          setFeedback('已复制')
        } catch {
          setFeedback('请选中代码复制')
        }
      }}>{feedback || '复制完整示例'}</button>
    </div>
    <pre tabIndex={0} aria-label="Python 签名和回调示例"><code>{paymentExample}</code></pre>
  </>
}

function Docs() {
  const [agentOrigin, setAgentOrigin] = useState<ModalOrigin | null>(null)
  return <>
    <Reader title="接入文档"
      intro="支持易支付 V1 与 REST JSON，可一键复制 AI Agent 接入提示词。"
      actions={<button type="button" className="btn primary"
        onClick={e => setAgentOrigin(originFromEvent(e) ?? { x: window.innerWidth / 2, y: window.innerHeight / 2 })}>
        <Bot size={15} /> Agent 一键接入
      </button>}
      contents={[['start', '注册与开店'], ['gateway', 'AI Gateway 接入范本'], ['domains', '域名与应用'], ['amount', '分流、费用与限额'],
        ['api', '下单接口'], ['query', '查询接口'], ['rest', 'REST JSON 接口'], ['sign', '签名与幂等'], ['notify', '回调与对账'],
        ['example', 'Python 示例'], ['checklist', '上线验收'], ['troubleshooting', '常见故障']]}>
    <section id="start" className="stack">
      <h2>01　注册与开店</h2>
      <CopyValue label="网关地址 · PUBLIC_URL" value={location.origin} />
      <p>准备一个可收信的邮箱、有权使用的数字发或 CatFK 店铺、可修改 DNS 的域名和可接收公网 HTTPS 请求的服务端。商户业务系统发起订单，SelenPay Cloud 选择绑定店铺、生成收银台并查单，确认支付状态后再通知你的服务端。SelenPay Cloud 只提供接入、回调与对账能力。</p>
      <ol>
        <li><a href="/register">注册账户</a>，阅读<a href="/terms">服务条款</a>和<a href="/privacy">隐私政策</a>，分别勾选确认。设置至少 12 个字符、最多 72 字节的密码。注册、验证邮箱和登录各需一次 Cap。邮件码有效 15 分钟，重新申请后使用最新一封。</li>
        <li>在<a href="/dashboard/shops">店铺管理</a>新建店铺，选择数字发（<code>https://www.shuzifa.com/shopApi</code>）或 CatFK（<code>https://catfk.com/shopApi</code>）。已有店铺不能更换平台，Token 不能跨平台使用。</li>
        <li>点击“商家中心”，在官方页面登录，按平台要求开通相关支付能力并创建或选择已上架商品。确认商品归属、单价、库存、最低购买量、购买上限和实际支付渠道。若窗口内无法登录，请在新标签打开。SelenPay Cloud 不读取官方登录状态。</li>
        <li>返回配置，填写同平台的完整 <code>/item/商品ID</code> 链接或商品 ID，点击“自动检测”即可查看报价，无需店铺 Token。也可直接手动配置。</li>
        <li>免 Token 模式只查询支付宝 PC（1）、微信 Native（4）和微信 JSPay（5）的报价。获得报价不代表店铺已开通该渠道。请在商家中心确认后，在同一店铺里勾选所有已开通的渠道，只占 1 个店铺额度。勾选后会按渠道自动显示平台费率和每单最低费用。</li>
        <li>如需查询店铺已开通的渠道，可在“高级设置”填写对应平台的店铺 Token。编辑时留空保留原 Token，勾选“保存时清除已存 Token”并保存即可改用免 Token 模式。</li>
        <li>检测只查询商品、渠道和起购数量的报价，不下单、不自动保存。商品 ID 允许 1–128 个英文字母、数字、下划线或短横线。请核对回填值与渠道，填写限额和优先级，启用并保存，再点“探测”。切换平台会清空商品与 Token。提供 Token 后若查询失败，系统不会自动改用免 Token 模式。</li>
      </ol>
      <p>在<a href="/dashboard/billing">套餐与用量</a>核对资源额度。停用的应用和店铺仍占用配置名额。套餐周期与 UTC+8 自然月的订单计数分别计算。有效账户每日可按北京时间（UTC+8）在控制台签到 1 次，随机领取 1~10 单当月订单额度，当月有效、不跨月结转。</p>
    </section>
    <section id="gateway" className="stack">
      <h2>02　AI Gateway 接入范本</h2>
      <p>本节是一个抽象的商户业务系统范本，名称可替换为你的 AI Gateway 或其他业务服务。SelenPay Cloud 只作为金额与支付状态中间件，负责创建支付订单、生成收银台、查询状态和发送回调。它不生成、不校验、不保存兑换码，也不管理 AI Gateway 的余额、用户额度、发货或退款。</p>
      <p>AI Gateway 负责识别业务用户、创建唯一充值单、维护余额或额度账本、决定发货和履约。建议使用 <code>param</code> 传业务用户 ID 或充值档位，使用 <code>out_trade_no</code> 传 AI Gateway 自己生成的唯一充值单号。不要把密码、Token 或银行卡信息放进这些字段。</p>
      <h3>金额与字段映射</h3>
      <div className="table-wrap"><table><thead><tr><th>AI Gateway 字段</th><th>SelenPay 请求</th><th>含义</th></tr></thead><tbody>
        <tr><td>业务充值本金</td><td><code>money=10.00</code></td><td>AI Gateway 要增加的业务金额。SelenPay 用它作为商户本金。</td></tr>
        <tr><td>唯一充值单号</td><td><code>out_trade_no=gw_...</code></td><td>AI Gateway 唯一键，重复请求必须复用同一单号和相同业务字段。</td></tr>
        <tr><td>业务用户或档位</td><td><code>param=user_123:pro</code></td><td>原样透传，回调和查单时比对。它不是 SelenPay 的用户或账本字段。</td></tr>
        <tr><td>支付方式</td><td><code>type=wxpay</code> / <code>alipay</code></td><td>与应用启用的支付方式匹配。</td></tr>
        <tr><td>回调地址</td><td><code>notify_url=https://gateway.example/notify</code></td><td>AI Gateway 的服务端 HTTPS 回调地址，必须先验证域名。</td></tr>
      </tbody></table></div>
      <p>示例流程是：AI Gateway 业务本金 ¥10 → 发送 <code>money=10.00</code> → 上游数字发可能按渠道收取费用并返回 <code>pay_amount=10.60</code> → SelenPay Cloud 回调实际 V1 字段中的 <code>money=10.00</code>。当前回调格式不提供 <code>pay_amount</code> 字段，不能把它写成回调字段或假定回调包含实付额。需要实付和费用时，AI Gateway 以建单响应中的 <code>fee</code>、<code>pay_amount</code> 保存值及服务端 <code>api.php?act=order</code> 查询结果核对。</p>
      <h3>标准流程</h3>
      <ol>
        <li>AI Gateway 在自己的数据库创建状态为 <code>pending</code> 的充值单，生成唯一 <code>out_trade_no</code>，记录业务用户 ID、充值档位、期望本金 ¥10 和 <code>param</code>。</li>
        <li>AI Gateway 服务端签名请求并调用 <code>/mapi.php</code> 或使用 <code>/submit.php</code> 页面跳转。保存返回的 <code>trade_no</code>、<code>money</code>、<code>fee</code>、<code>pay_amount</code> 和 <code>payurl</code>。仅把 payurl 交给当前用户。</li>
        <li>付款后，AI Gateway 的回调处理器验签，再使用服务端密钥调用 <code>/api.php</code> 的 <code>act=order</code> 主动查单。比对 PID、<code>trade_no</code>、<code>out_trade_no</code>、<code>type</code>、<code>money</code>、<code>param</code> 和已付款状态。回调本身没有 <code>pay_amount</code>，不要从回调猜测实付。</li>
        <li>通过所有核对后，在一个数据库事务中以 <code>out_trade_no</code> 为唯一键写入充值结果并增加业务用户 ¥10 余额或额度。该账本、余额变化和履约任务完全属于 AI Gateway。</li>
        <li>事务提交成功后返回纯文本 <code>success</code>。对重复回调，如果相同充值单已完成，直接返回 success 且不重复增加余额。查单失败、金额不一致或状态待核实时返回非 2xx，等待 SelenPay 重试。</li>
      </ol>
      <h3>AI Gateway 内部事件示例</h3>
      <p>下面是 AI Gateway 可以自行生成的内部 JSON 事件。它不是 SelenPay Cloud 的回调格式，也不会由 SelenPay 发送。</p>
      <pre><code>{`{
  "event": "credit.recharge.confirmed",
  "source": "ai-gateway",
  "user_id": "user_123",
  "out_trade_no": "gw_20261219_000001",
  "trade_no": "20261219123456abcdef",
  "param": "user_123:pro",
  "principal": "10.00",
  "pay_amount": "10.60",
  "fee": "0.60",
  "currency": "CNY",
  "status": "confirmed",
  "occurred_at": "2026-12-19T12:34:56+08:00"
}`}</code></pre>
      <h3>异常与结果页面</h3>
      <p>金额不一致时停止增加余额，保留原始回调和查单结果，标记 <code>manual_review</code> 并联系商户或运营方核对。重复通知、迟到付款和待核实订单都按充值单号维持状态机，不换号重下、不重复付款。AI Gateway 的充值结果页向用户展示自己的充值单号、SelenPay <code>trade_no</code>、本金、已知渠道费用和当前状态。浏览器返回只用于展示，最终结果以服务端查单和回调为准。</p>
    </section>
    <section id="domains" className="stack">
      <h2>03　验证域名并创建应用</h2>
      <ol>
        <li>在<a href="/dashboard/apps">应用管理</a>新建应用，选择至少一种支付方式并绑定本账户下匹配的店铺。一个应用可同时绑定两种平台。</li>
        <li>输入精确主机名，例如 <code>pay.example.com</code>，点击“验证域名”。每个主机名单独验证，不带协议、通配符、端口、路径或末尾的点。云端接受最长 243 个字符的 ASCII 域名。</li>
        <li>在 DNS 服务商处添加 TXT。完整记录名为 <code>_selenpay.pay.example.com</code>。若服务商自动追加 <code>example.com</code>，主机记录只填 <code>_selenpay.pay</code>。记录值原样复制控制台生成的字符串，不能填应用 KEY。</li>
        <li>用下面的命令检查公网解析。记录值一致后点击“重新验证”，确认域名已加入列表。通知和返回地址的主机名不同，就分别验证。不要将尚有回调的域名从应用中移除。</li>
      </ol>
      <pre><code>dig +short TXT _selenpay.pay.example.com</code></pre>
      <p>通知地址用于服务器接收 GET 请求，例如 <code>https://pay.example.com/notify</code>。返回地址用于付款人回到业务页面，可留空。两者都用 HTTPS，主机须精确匹配，勿带显式端口、用户凭据、反斜杠或片段。建议使用无查询串的独立路径。</p>
      <p>非固定模式在下单字段为空时使用应用默认地址。固定模式要求填写通知地址，并在验签后覆盖请求中的两种地址，返回地址留空也会覆盖。先对实际提交的字段签名。保存后立即保管 PID 和只显示一次的 KEY，KEY 仅放服务端。</p>
      <h3>连接 TokenRouter</h3>
      <p>选择 EasyPay，<code>apiBase</code> 填本页顶部的网关地址，<code>pid</code> 和 <code>pkey</code> 填应用凭据。业务站点通知路径为 <code>/api/v1/payment/webhook/easypay</code>，返回路径为 <code>/payment/result</code>。关闭重复手续费和退款，推荐页面跳转模式。单独联调新实例，旧订单仍由原实例处理。TokenRouter 以 <code>COMPLETED</code> 为入账依据。</p>
      <p>重置后旧密钥立即失效，后续通知使用新密钥。停用应用会阻止新下单，历史订单仍可对账和通知。停用店铺不影响历史查单。</p>
    </section>
    <section id="amount" className="stack">
      <h2>04　分流、费用与限额</h2>
      <p>系统从应用绑定的已启用店铺中按支付方式筛选。优先级数字越小越先尝试，同值按店铺 ID 升序。检查本金上限、库存、购买量、实时报价及实付限额后选择一个店铺，不拆单。仅在尚未建单或上游明确拒绝该渠道时尝试下一家，结果不明时停止分流。</p>
      <div className="table-wrap"><table>
        <thead><tr><th>店铺平台</th><th>渠道 ID 与支付方式</th><th>预设费率</th><th>每单最低</th></tr></thead>
        <tbody>
          <tr><td>数字发</td><td>1 支付宝 PC、4 微信 Native、5 微信 JSPay</td><td>6%</td><td>¥0.10</td></tr>
          <tr><td>CatFK</td><td>1 支付宝 PC</td><td>1.8%</td><td>¥0.00</td></tr>
          <tr><td>CatFK</td><td>4 微信 Native、5 微信 JSPay</td><td>2.8%</td><td>¥0.00</td></tr>
        </tbody>
      </table></div>
      <p>新店铺和切换渠道时自动采用平台费率。旧店铺默认保留原配置，也可勾选“恢复平台费率”。<code>alipay</code> 匹配 1，<code>wxpay</code> 匹配 4 或 5。业务接口按支付方式请求，不传上游渠道 ID。</p>
      <p>用整数分计算。本金除以商品单价必须得到正整数购买量，满足起购量、库存及上限。整单本金乘费率，向上取整到分，再与每单最低费取较大值。业务订单接受的实付额为本金或本金加该费用。以实际建单确认金额为准。</p>
      <p>例如数字发按预设费率，¥1.00 本金的计算费用为 ¥0.06，最低费生效后为 ¥0.10。上游若收费，付款人付 ¥1.10，回调与查询的 <code>money</code> 仍为 ¥1.00。商户不要再把渠道费加进本金。</p>
      <p>CatFK 以店铺保证金对应的最高可收本金为准。选填后台显示的上限，勿填保证金余额。本金可等于上限，不含手续费。超过时跳过该店铺，留空或填 0 由平台判断。数字发无需保证金。</p>
      <p>单笔实付限额与每日累计实付限额均含手续费，0 表示网关不额外限制。按店铺配置和 UTC+8 建单日预占实付额度，待付及过期未关闭订单也计入。套餐则按确认付款的自然月计单，待付款先占名额 15 分钟。套餐到期或用量不足会阻止新单。</p>
    </section>
    <section id="api" className="stack">
      <h2>05　下单接口</h2>
      <p>使用 UTF-8 和 <code>application/x-www-form-urlencoded</code>。JSON 成功返回 code=1，业务错误返回 code=-1。查询建议用 POST，避免密钥进入网址和日志。</p>
      <div className="table-wrap"><table><thead><tr><th>路径</th><th>方法</th><th>参数与结果</th></tr></thead>
        <tbody>
          <tr><td>/submit.php</td><td>GET / POST</td><td>签名下单，303 跳转收银台</td></tr>
          <tr><td>/mapi.php</td><td>POST</td><td>签名下单，返回 JSON</td></tr>
          <tr><td>/api.php?act=order</td><td>GET / POST</td><td>pid、key、out_trade_no 或 trade_no，status=1 已付</td></tr>
          <tr><td>/api.php?act=orders</td><td>GET / POST</td><td>pid、key、page 从 1 开始，limit 默认 20，最多 50</td></tr>
          <tr><td>/api.php?act=query</td><td>GET / POST</td><td>pid、key，返回 pid、active、orders</td></tr>
        </tbody></table></div>
      <p>接口路径相对于网关地址。请求体上限 32 KiB。字段名限 1–128 个 ASCII 字母、数字及 <code>_.:-</code>。值不得包含 NUL、回车或换行。不要重复提交同名参数。查询接口兼容查询串与表单各一份完全相同的值。</p>
      <div className="table-wrap"><table><thead><tr><th>下单字段</th><th>要求</th><th>取值</th></tr></thead><tbody>
        <tr><td>pid</td><td>必填</td><td>已启用应用的商户号，按字符串传递。</td></tr>
        <tr><td>type</td><td>必填</td><td>应用已启用的 alipay 或 wxpay。</td></tr>
        <tr><td>out_trade_no</td><td>必填</td><td>同一 PID 下唯一，字符与长度限制同字段名。</td></tr>
        <tr><td>name</td><td>必填</td><td>商品名，非全空白，最多 256 个 UTF-8 字节。</td></tr>
        <tr><td>money</td><td>必填</td><td>人民币本金字符串，正数，整数部分 1–9 位，可带 1–2 位小数。不要货币符号、千位分隔或科学计数法。</td></tr>
        <tr><td>notify_url</td><td>条件必填</td><td>最终必须有有效通知地址。已配置默认值时可省略。</td></tr>
        <tr><td>return_url</td><td>可选</td><td>支付后返回商户的 HTTPS 地址。</td></tr>
        <tr><td>param</td><td>可选</td><td>透传字符串，最多 512 字节，不可含 &amp; 或 =，首尾不能有空白。</td></tr>
        <tr><td>clientip / device</td><td>可选</td><td>兼容字段，非空时参与签名。无需传递时省略。</td></tr>
        <tr><td>sign</td><td>必填</td><td>32 位小写十六进制签名，算法见下文。</td></tr>
        <tr><td>sign_type</td><td>推荐</td><td>填写 MD5，省略或为空也按 MD5 校验。</td></tr>
      </tbody></table></div>
      <h3>如何处理响应</h3>
      <p><code>/submit.php</code> 成功时返回 HTTP 303，浏览器跟随 Location 进入收银台。失败时也可能返回 HTTP 200 的 JSON。<code>/mapi.php</code> 成功时返回下面的字段。业务失败只返回 <code>code=-1</code> 和说明 <code>msg</code>，不要仅按 HTTP 状态判断。</p>
      <ul>
        <li><code>code</code> 为整数 1，<code>msg</code> 为 success，<code>trade_no</code> 为网关订单号。保存它与商户单号的对应关系。建单成功还未确认支付。</li>
        <li><code>money</code> 本金、<code>fee</code> 渠道费、<code>pay_amount</code> 实付均为两位小数的元字符串。展示实际费用后再引导付款。</li>
        <li><code>payurl</code> 为完整收银台地址，<code>qrcode</code> 为二维码内容字符串，可能为空。为空时打开 payurl。把链接和二维码当作敏感凭据，不写进公开日志。</li>
      </ul>
    </section>
    <section id="query" className="stack">
      <h2>06　查询接口</h2>
      <p>在服务端向 <code>/api.php</code> 提交表单。通用参数为 <code>act</code>、<code>pid</code> 和应用密钥 <code>key</code>。这里直接校验密钥，无需 sign。避免自动跟随重定向、记录请求体或把查询链接交给浏览器。</p>
      <pre><code>{`printf '%s' "$KEY" | curl --silent --show-error --request POST "$PUBLIC_URL/api.php" \\
  --data-urlencode act=order --data-urlencode "pid=$PID" \\
  --data-urlencode "out_trade_no=$OUT_TRADE_NO" \\
  --data-urlencode key@-`}</code></pre>
      <p><strong>order · 单笔查询。</strong>提供 <code>out_trade_no</code> 或 <code>trade_no</code>。两者都传时必须指向同一笔订单。创建中或待核实时返回业务错误。成功时 code、msg 与以下字段位于同一层。</p>
      <div className="table-wrap"><table><thead><tr><th>返回字段</th><th>含义</th></tr></thead><tbody>
        <tr><td>pid、trade_no、out_trade_no</td><td>字符串。分别为应用 PID、网关单号、商户单号。</td></tr>
        <tr><td>name、type、param、money</td><td>商品名、支付方式、透传内容及本金。未传 param 时为空串。</td></tr>
        <tr><td>status、trade_status</td><td>整数 1 与 TRADE_SUCCESS 表示已支付。其他情况为 0 与 WAIT_BUYER_PAY，包含过期未付。</td></tr>
        <tr><td>addtime、endtime</td><td>创建与确认付款时间，UTC+8，格式 YYYY-MM-DD HH:mm:ss。未确认付款时 endtime 为空串。</td></tr>
      </tbody></table></div>
      <p><strong>orders · 商户列表。</strong>可选 <code>page</code> 从 1 开始，<code>limit</code> 为 1–50，默认或超范围时取 20。按创建时间和网关单号倒序返回 code、msg、data 数组和本页条数 count。各行含上表字段及 <code>state</code>（creating、pending、unknown、paid、expired），不含逐行 code 或 msg。</p>
      <p><strong>query · 商户信息。</strong>无需附加参数。除 code、msg 外，返回 pid、整数 active（1 启用、0 停用）及历史订单总数 orders。active 不代表套餐额度或渠道可用。SelenPay Cloud 不提供余额、结算、分账、提现、资金托管、代收、退款或上游关单接口。</p>
    </section>
    <section id="rest" className="stack">
      <h2>07　REST JSON 接口（链接与二维码）</h2>
      <p>除易支付 V1 外，自研服务端可使用 REST JSON 接口直接建单与查单，一次获取收银台链接、二维码原文、二维码图片地址与上游支付链接。该接口不替代易支付 V1，也不改变服务端回调格式或技术中间件边界。</p>
      <div className="table-wrap"><table><thead><tr><th>路径</th><th>方法</th><th>说明</th></tr></thead><tbody>
        <tr><td><code>/api/v1/payments</code></td><td>POST</td><td>JSON 建单，返回收银台链接、二维码与实付信息（同单号同参数幂等复用）</td></tr>
        <tr><td><code>/api/v1/payments/{'{id}'}</code></td><td>GET</td><td>按 <code>trade_no</code> 或 <code>out_trade_no</code> 查单（可选 <code>?by=trade_no</code> / <code>?by=out_trade_no</code>）</td></tr>
      </tbody></table></div>
      <p>使用请求头 <code>Authorization: Bearer &lt;pid&gt;:&lt;key&gt;</code> 认证，复用意支付应用 PID 与密钥，密钥不进入网址查询串。仅限服务端调用，勿在浏览器暴露密钥。建单要求 <code>Content-Type: application/json</code>，拒绝未知字段与多余内容，并受同一域名白名单与套餐配额约束。</p>
      <pre><code>{`curl --silent --show-error --request POST "$PUBLIC_URL/api/v1/payments" \\
  -H "Authorization: Bearer $PID:$KEY" \\
  -H "Content-Type: application/json" \\
  -d '{"out_trade_no":"demo-rest-001","type":"wxpay","money":"10.00","name":"账户充值","notify_url":"https://merchant.example/notify"}'`}</code></pre>
      <div className="table-wrap"><table><thead><tr><th>返回字段</th><th>含义</th></tr></thead><tbody>
        <tr><td><code>pid</code>、<code>trade_no</code>、<code>out_trade_no</code></td><td>应用 PID、网关单号、商户单号。</td></tr>
        <tr><td><code>state</code></td><td>订单状态：<code>pending</code>（待付）、<code>paid</code>（已付）、<code>expired</code>（已过期）。创建中或待核实时返回 HTTP 409。</td></tr>
        <tr><td><code>money</code>、<code>fee</code>、<code>pay_amount</code></td><td>商户本金、渠道费用与实付金额（两位小数人民币字符串）。</td></tr>
        <tr><td><code>pay_url</code>、<code>checkout_url</code></td><td>SelenPay 收银台地址与上游直付地址；仅在 <code>state=pending</code> 且未过期时返回，否则为空串。</td></tr>
        <tr><td><code>qr_code</code>、<code>qr_image_url</code></td><td>上游二维码原文与 <code>/qr/{'{token}'}</code> PNG 图片地址；仅待付且成功提取二维码时返回，否则为空串。</td></tr>
        <tr><td><code>created_at</code>、<code>expires_at</code>、<code>paid_at</code></td><td>Unix 秒级时间戳；未确认付款时 <code>paid_at</code> 为 <code>null</code>。</td></tr>
      </tbody></table></div>
      <p>所有错误响应统一返回 HTTP 4xx/5xx 与 <code>{'{"error":{"code":"...","message":"..."}}'}</code>。请勿仅凭用户打开或跳转收银台判定入账，仍须以签名回调加服务端查单为准。</p>
    </section>
    <section id="sign" className="stack">
      <h2>08　签名与幂等</h2>
      <p>跳过 sign、sign_type 和空值，按字段名 ASCII 升序将未编码的 key=value 用 &amp; 连接，末尾直接追加 KEY。对 UTF-8 字节计算 MD5，取小写十六进制，最后再编码表单。</p>
      <p>以下是排序后的示例。末尾紧接真实密钥，不加连接符或字段名。空格、中文、小数位数和 URL 按原始字符串参与计算。接收通知时先解码一次，拒绝重复键，再按同一规则验签。</p>
      <pre><code>money=1.00&amp;name=接入验收&amp;notify_url=https://pay.example.com/notify&amp;out_trade_no=demo-001&amp;pid=123456789&amp;type=wxpay</code></pre>
      <p>以 <code>(pid, out_trade_no)</code> 作为业务唯一键。先落库，再生成付款请求。仅待付且建单未满 15 分钟的订单可复用。重试要保持本金、方式、名称、最终通知和返回地址、附加参数一致。已结束订单应查单，创建中或结果不明时不要换号重下。</p>
      <p>MD5 仅用于 V1 兼容。始终走 HTTPS，使用恒定时间比较签名。不要记录请求体、完整查询串和收银台路径。</p>
    </section>
    <section id="notify" className="stack">
      <h2>09　回调与对账</h2>
      <p>支付确认后，网关以 GET 请求 notify_url，携带 pid、trade_no、out_trade_no、type、name、money、trade_status=TRADE_SUCCESS、可选 param 和签名。</p>
      <p>签名字段为 <code>sign</code> 和 <code>sign_type=MD5</code>，不含实付或手续费。网关签名后将字段写入通知 URL，覆盖同名参数。原 URL 的其他参数不参与网关签名。建议使用无查询串的独立路径。付款后提供的返回链接也带签名，浏览器访问它不构成付款凭证。</p>
      <ol>
        <li>校验 PID、签名、交易状态并找到本地订单。按双方单号向固定网关主动查单。比对双方单号、PID、方式、本金、名称、附加参数和已付款状态。不要从通知参数读取网关地址或密钥。</li>
        <li>在事务中完成唯一状态迁移和业务入账，或写入可靠的履约任务。对同一笔已核实的重复通知直接确认，不重复发货。若同一商户单号对应不同网关单号，停止自动履约并核查。</li>
        <li>提交事务后返回 HTTP 2xx。响应体最多 1024 字节，去除首尾空白后必须恰好为小写纯文本 <code>success</code>。不要返回 JSON、HTML、引号或跳转。查单或落库失败时返回非 2xx，保留重试机会。</li>
      </ol>
      <p>通知只访问公网，不跟随重定向，单次超时 8 秒。失败后约从 10 秒开始指数退避，间隔最长一小时，自动尝试最多 12 次。可在<a href="/dashboard/webhooks">回调日志</a>按网关单号查看结果，修复后从<a href="/dashboard/orders">订单记录</a>重发已付通知。</p>
      <p>网关依据上游交易号查单，核对建单确认额与冻结实付额。上游有返回金额时必须精确匹配。建单约 3 秒后开始核查，正常情况下前 5 分钟约每 5 秒，随后约每 15 秒。满 15 分钟收银台停止展示付款入口，后台仍约每 10 分钟核查迟到付款。网络错误、缺失凭证或排队会影响核查。</p>
    </section>
    <section id="example" className="stack">
      <h2>10　运行签名与回调示例</h2>
      <p>示例仅用 Python 标准库。下载到可写的独立目录，通过服务端环境注入 <code>PUBLIC_URL</code>、<code>PID</code>、<code>KEY</code>、<code>NOTIFY_URL</code>。网关地址取本页顶部的值。通知地址使用已验证的 HTTPS 主机和 <code>/notify</code> 路径，不加查询参数。若启用固定地址，确保配置与此一致。</p>
      <p>可选 <code>RETURN_URL</code>、<code>METHOD</code>（默认 wxpay）和 <code>MONEY</code>（默认 1.00）。选择真实有效的商品金额，示例要求两位小数。把公网 HTTPS 的 /notify 反代到本机 127.0.0.1:8090/notify，保留查询参数且不要添加重定向或交互验证。</p>
      <pre><code>python3 merchant.py serve</code></pre>
      <p>另开终端，使用相同工作目录和环境变量执行下一条命令。每次都会向本地 <code>merchant.sqlite</code> 写入新单并输出签名链接。打开链接会真实建单，实际支付会产生扣款。请勿将地址交给第三方或重复执行来重试同一订单。</p>
      <pre><code>python3 merchant.py create</code></pre>
      <p>回调示例把已核对的交易和唯一履约任务写入同一事务。它不执行实际发货。上线前接入自己的订单库和幂等任务消费者，并使用生产级 HTTP 服务替代本地示例服务器。</p>
      <Example />
    </section>
    <section id="checklist" className="stack">
      <h2>11　上线验收</h2>
      <ol>
        <li>使用独立应用和获准测试的店铺，核对域名、公网证书、商品原价、支付方式、优先级、库存和可用额度。逐个测试实际启用的渠道。</li>
        <li>发起符合单价和起购量的小额订单。核对收款方、本金、手续费和实付。付款前用同一商户单号和相同字段重试，确认仍为同一网关订单。</li>
        <li>付款后调用 <code>act=order</code>，确认 status 为 1、双方单号和本金一致。在控制台检查回调成功，业务系统仅履约一次。示例可用下方命令检查任务。</li>
        <li>对同一笔已付订单手动重发通知，确认没有新增履约任务。单独测试未付款、超时、错误签名和暂时不可用的回调，确认没有误发货，恢复后能对账。</li>
        <li>上线前关闭敏感日志，限制密钥及数据库访问，建立待核实和迟到付款处理流程。切流后保留旧实例的历史订单查询和回调能力。</li>
      </ol>
      <pre><code>{`python3 -c 'import sqlite3; print(sqlite3.connect("merchant.sqlite").execute("SELECT ref, trade FROM deliveries").fetchall())'`}</code></pre>
    </section>
    <section id="troubleshooting" className="stack">
      <h2>12　常见故障</h2>
      <h3>验证码未收到或验证失败</h3>
      <p>检查邮箱拼写、垃圾邮件及最新一封邮件。注册、邮箱验证和登录分别完成 Cap，挑战和一次性凭据各有效 5 分钟。遇到频率限制请稍后重试，避免连续申请覆盖旧码。</p>
      <h3>TXT 一直未通过或地址未授权</h3>
      <p>检查 DNS 是否重复拼接主域名、记录值是否完整。核对实际生效的通知及返回主机，包括固定模式覆盖项。使用标准 HTTPS 地址，不显式写 :443。</p>
      <h3>商户认证失败或签名错误</h3>
      <p>核对 PID 与当前 KEY 是否配对、应用是否启用。先排序再编码，排除空值，不要把 1.0 改成 1.00 后沿用原签名。检查加号、空格、中文及 URL 是否被重复编码。查询用 key，下单用 sign。</p>
      <h3>无法建单、金额不符或二维码为空</h3>
      <p>检查应用绑定、渠道开通、单价倍数、库存、CatFK 本金上限、实付限额及当月用量。商品和单价通常缓存一分钟，刷新失败可能沿用上次数据，批量报价仍实时核验。先探测店铺，确认无重复加费。已成功建单但无二维码时打开 payurl。</p>
      <h3>订单待核实、过期后扣款或已付未到账</h3>
      <p>不要换号重下或再次付款。在订单记录按完整商户单号或网关单号查询，符合条件时主动查单。缺少上游交易号或可信建单金额时需核对店铺流水并人工对账。已付但业务未完成时，检查日志中的网络错误、HTTP 状态、商户实际响应和验签密钥，修复后重发。切勿伪造通知。</p>
      <p>仍无法定位时，请将发生时间、网关单号和脱敏错误信息发至 <SupportEmail />。不要发送 KEY、Token、支付链接、二维码或验证码。</p>
    </section>
  </Reader>
  {agentOrigin && <AgentGuideDialog origin={agentOrigin} close={() => setAgentOrigin(null)} />}
  </>
}

export default function Public() {
  const path = location.pathname.replace(/\/+$/, '')
  const { theme, toggle } = useTheme()
  useEffect(() => {
    document.title = `${titles[path] || 'SelenPay Cloud 支付接入中间件'} · SelenPay Cloud`
  }, [path])
  if (!path) {
    return <>
      <Home />
      <ToastHost />
    </>
  }
  return <div className="public">
    <header>
      <div className="public-header-inner">
        <Brand />
        <nav className="row">
          <a href="/docs">接入文档</a>
          <a href="/dashboard">控制台</a>
          <ThemeToggle theme={theme} onToggle={toggle} />
          <a className="btn primary" href={path === '/login' ? '/register' : '/login'}>{path === '/login' ? '注册账户' : '登录'}</a>
        </nav>
      </div>
    </header>
    <main>{path === '/docs' ? <Docs />
      : path === '/terms' || path === '/privacy' ? <Legal privacy={path === '/privacy'} />
      : titles[path] ? <div className="auth-layout">
        <div className="auth-showcase">
          <Starfield density={85} />
          <CharacterMoon />
          <h2>SELENPAY CLOUD</h2>
          <p>支付接入与回调中间件</p>
        </div>
        <Auth initialPath={path} />
      </div>
      : <div className="sp-center">页面不存在<a href="/">返回首页</a></div>}</main>
    <SiteFooter />
    <ToastHost />
  </div>
}
