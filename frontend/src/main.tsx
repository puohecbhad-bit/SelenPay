import { useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  ArrowUpRight, BookOpen, Bot, Boxes, CalendarCheck2, ChevronDown,
  CircleDollarSign, CreditCard, Flame, HelpCircle, Home,
  Layers, LogOut, Menu, ReceiptText, RefreshCw, Settings,
  Sparkles, Store, User, Webhook, X, type LucideIcon,
} from 'lucide-react'
import './global.css'
import { api, type PageProps, type State } from './api'
import { AgentGuideDialog, originFromEvent, type ModalOrigin } from './AgentGuide'
import { ToastHost, applyTheme, getInitialTheme, toast, useTheme } from './theme'
import { Brand, CharacterMoon, SiteFooter, ThemeToggle, statusTone, statuses } from './ui'
import Public from './Public'
import Apps from './Apps'
import Orders from './Orders'
import Subscription, { plans } from './Subscription'

const routes = [
  ['', '首页', Home, Overview],
  ['/apps', '应用管理', Boxes, Apps],
  ['/shops', '店铺管理', Store, Apps],
  ['/orders', '订单记录', ReceiptText, Orders],
  ['/webhooks', '回调日志', Webhook, Orders],
  ['/billing', '套餐与用量', CreditCard, Billing],
  ['/settings', '账户设置', Settings, Account],
] as const

const serviceRoutes = [
  { path: '/dashboard/apps', label: '应用管理', icon: Boxes },
  { path: '/dashboard/shops', label: '店铺管理', icon: Store },
  { path: '/dashboard/orders', label: '订单记录', icon: ReceiptText },
  { path: '/dashboard/webhooks', label: '回调日志', icon: Webhook },
] as const

const normalizePath = (p: string) => p.replace(/\/+$/, '') || '/'
const planName = (state: State) => plans.find(plan => plan.id === state.plan)?.name ?? state.plan
const expiry = (state: State) => state.expires
  ? `${new Date(state.expires * 1000).toLocaleDateString('zh-CN')} 到期`
  : '长期有效'
const message = (error: unknown) => error instanceof Error ? error.message : '操作失败，请重试'

function Logout() {
  const [busy, setBusy] = useState(false)
  async function logout() {
    setBusy(true)
    try {
      await api('/cloud/logout', {})
      location.replace('/login')
    } catch (error) {
      toast.error(message(error))
      setBusy(false)
    }
  }
  return <button className="btn" onClick={logout} disabled={busy}>
    <LogOut size={15} />退出登录
  </button>
}

function ProgressBar({ label, used, limit }: { label: string; used: number; limit: number }) {
  const ratio = limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 0
  const level = ratio >= 95 ? 'danger' : ratio >= 80 ? 'warn' : 'ok'
  return <div className="n-progress-track" role="progressbar" aria-label={`${label}用量`}
    aria-valuenow={used} aria-valuemin={0} aria-valuemax={limit || 1}>
    <div className="n-progress-fill" data-level={level} style={{ width: `${ratio}%` }} />
  </div>
}

function CheckinCard({ state, refresh }: Pick<PageProps, 'state' | 'refresh'>) {
  const [busy, setBusy] = useState(false)
  const [rolled, setRolled] = useState<number | null>(null)
  const [celebrate, setCelebrate] = useState(false)
  const locked = useRef(false)
  const checkin = state.checkin
  if (!checkin) return null
  const expired = state.plan !== 'free' && state.expires > 0 && state.expires * 1000 <= Date.now()

  async function handleCheckin() {
    if (locked.current || busy || !checkin || checkin.checked_in || expired) return
    locked.current = true
    setBusy(true)
    try {
      const res = await api<{ msg?: string; bonus?: number }>('/cloud/checkin', {})
      const gain = res.bonus ?? 0
      if (gain > 0) setRolled(gain)
      setCelebrate(true)
      toast.success(gain > 0 ? `签到成功，随机获得 ${gain} 单当月订单额度` : (res.msg || '签到成功'))
      await refresh()
      window.setTimeout(() => setCelebrate(false), 900)
    } catch (err) {
      toast.error(message(err))
      await refresh()
    } finally {
      locked.current = false
      setBusy(false)
    }
  }

  return <section className="card sp-checkin-card" data-celebrate={celebrate}>
    <div className="sp-between">
      <div className="row">
        <CalendarCheck2 size={17} style={{ color: 'var(--sakura)' }} />
        <h2>每日签到</h2>
      </div>
      {checkin.streak > 0
        ? <span className="badge" data-tone="sakura"><Flame size={13} /> 连续 {checkin.streak} 天</span>
        : <span className="badge">{checkin.today}</span>}
    </div>
    <div className="sp-checkin-stat">
      <div className="sp-mini-stat">
        <span>今日已领</span>
        <b>{checkin.checked_in ? `+${checkin.today_bonus} 单` : '待领取'}</b>
      </div>
      <div className="sp-mini-stat">
        <span>本月累计（{checkin.month_days} 天）</span>
        <b>+{checkin.month_bonus} 单</b>
      </div>
    </div>
    {rolled !== null && <div className="sp-checkin-pop" role="status">
      <Sparkles size={14} /> 本次随机获得 +{rolled} 单当月订单额度！
    </div>}
    <small>
      {expired ? '套餐已过期，续费后可签到'
        : checkin.checked_in
          ? '今日已领 · 当月有效'
          : `UTC+8 每日一次 · 当月有效`}
    </small>
    <button type="button" className={checkin.checked_in ? 'btn sp-checkin-done' : 'btn sakura'}
      disabled={busy || checkin.checked_in || expired} onClick={handleCheckin}>
      {busy ? '抽取中…'
        : checkin.checked_in ? `今日已签 (+${checkin.today_bonus} 单)`
        : <><Sparkles size={15} /> 签到领 {checkin.min_reward}~{checkin.max_reward} 单</>}
    </button>
  </section>
}

function Usage({ state, refresh, pathname, navigate, showCheckin = false }: PageProps & { showCheckin?: boolean }) {
  const [busy, setBusy] = useState(false)
  const locked = useRef(false)
  const resources: [LucideIcon, string, number, number][] = [
    [ReceiptText, '本月订单额度', state.used, state.quota],
    [Boxes, '应用数量', state.apps.length, state.max_apps],
    [Store, '店铺数量', state.shops.length, state.max_shops],
  ]
  const checkin = state.checkin
  const bonus = state.bonus_quota ?? checkin?.month_bonus ?? 0
  const baseQuota = state.base_quota ?? Math.max(0, state.quota - bonus)
  const expired = state.plan !== 'free' && state.expires > 0 && state.expires * 1000 <= Date.now()

  async function handleInlineCheckin() {
    if (locked.current || busy || !checkin || checkin.checked_in || expired) return
    locked.current = true
    setBusy(true)
    try {
      const res = await api<{ msg?: string; bonus?: number }>('/cloud/checkin', {})
      const gain = res.bonus ?? 0
      toast.success(gain > 0 ? `签到成功，随机获得 ${gain} 单当月订单额度` : (res.msg || '签到成功'))
      await refresh()
    } catch (err) {
      toast.error(message(err))
      await refresh()
    } finally {
      locked.current = false
      setBusy(false)
    }
  }

  return <section className="card stack sp-usage">
    <div className="sp-between">
      <h2>套餐与资源用量</h2>
      <span className="badge" data-tone="success">{planName(state)}</span>
    </div>
    {resources.map(([Icon, label, used, limit]) => <div key={label}>
      <div className="sp-between">
        <span className="row"><Icon size={15} />{label}</span>
        <span><b>{used.toLocaleString()}</b> <span className="muted">/ {limit.toLocaleString()}</span></span>
      </div>
      <ProgressBar label={label} used={used} limit={limit} />
      {label === '本月订单额度' && bonus > 0 && <small className="sp-quota-note">
        含套餐 {baseQuota.toLocaleString()} 单 + 本月签到 +{bonus.toLocaleString()} 单
      </small>}
    </div>)}
    {showCheckin && checkin && <div className="sp-checkin">
      <div className="sp-between">
        <div className="stack sp-checkin-copy">
          <span className="row"><CalendarCheck2 size={15} style={{ color: 'var(--sakura)' }} /><b>每日签到</b>
            {checkin.streak > 0 && <span className="badge" data-tone="sakura">连续 {checkin.streak} 天</span>}
          </span>
          <small>
            {expired ? '套餐已过期，续费后可签到'
              : checkin.checked_in
                ? `今日 +${checkin.today_bonus} 单 · 本月 +${checkin.month_bonus} 单（${checkin.month_days} 天）`
                : `随机 +${checkin.min_reward}~${checkin.max_reward} 单（当月有效）`}
          </small>
        </div>
        <button type="button" className={checkin.checked_in ? 'btn btn-sm sp-checkin-done' : 'btn btn-sm sakura'}
          disabled={busy || checkin.checked_in || expired} onClick={handleInlineCheckin}>
          {busy ? '签到中…' : checkin.checked_in ? '今日已签' : '每日签到'}
        </button>
      </div>
    </div>}
    <div className="sp-between muted">
      <span>{expiry(state)}</span>
      {pathname === '/dashboard' && <a href="/dashboard/billing" onClick={e => {
        if (navigate) { e.preventDefault(); navigate('/dashboard/billing') }
      }}>管理套餐 <ArrowUpRight size={14} /></a>}
    </div>
  </section>
}

function Overview({ state, refresh, pathname, navigate }: PageProps) {
  const { stats, orders } = state
  const [agentOrigin, setAgentOrigin] = useState<ModalOrigin | null>(null)
  const go = (to: string) => (e: React.MouseEvent<HTMLAnchorElement>) => {
    if (navigate && to.startsWith('/dashboard')) {
      e.preventDefault()
      navigate(to)
    }
  }
  const bonus = state.bonus_quota ?? state.checkin?.month_bonus ?? 0
  return <div className="stack">
    <div className="n-stat-grid">
      <a href="/dashboard/orders" onClick={go('/dashboard/orders')} className="n-stat-card">
        <span className="n-stat-label">今日已确认金额 <CircleDollarSign size={15} style={{ color: 'var(--primary)' }} /></span>
        <span className="n-stat-value primary"><small>¥</small>{stats.total}</span>
      </a>
      <a href="/dashboard/orders" onClick={go('/dashboard/orders')} className="n-stat-card">
        <span className="n-stat-label">今日订单数 <ReceiptText size={15} /></span>
        <span className="n-stat-value">{stats.count}</span>
      </a>
      <a href="/dashboard/orders" onClick={go('/dashboard/orders')} className="n-stat-card">
        <span className="n-stat-label">今日已支付 <Sparkles size={15} style={{ color: 'var(--primary)' }} /></span>
        <span className="n-stat-value">{stats.paid}</span>
      </a>
      <a href="/dashboard/webhooks" onClick={go('/dashboard/webhooks')} className="n-stat-card">
        <span className="n-stat-label">回调重试中 <Webhook size={15} style={{ color: stats.retry > 0 ? 'var(--warning)' : undefined }} /></span>
        <span className="n-stat-value">{stats.retry}</span>
      </a>
    </div>

    <div className="sp-overview-grid">
      <section className="card">
        <div className="natfrp-profile-card">
          <div className="stack" style={{ gap: 8 }}>
            <div className="row">
              <h2>欢迎回来</h2>
              <span className="badge" data-tone="success">{planName(state)}</span>
            </div>
            <small>{state.email} · {expiry(state)}</small>
            <div className="row" style={{ marginTop: 4 }}>
              <a className="btn primary btn-sm" href="/dashboard/apps" onClick={go('/dashboard/apps')}>
                <Boxes size={14} /> 管理应用
              </a>
              <a className="btn btn-sm" href="/dashboard/shops" onClick={go('/dashboard/shops')}>
                <Store size={14} /> 管理店铺
              </a>
              <button type="button" className="btn btn-sm"
                onClick={e => setAgentOrigin(originFromEvent(e) ?? { x: window.innerWidth / 2, y: window.innerHeight / 2 })}>
                <Bot size={14} /> Agent 接入
              </button>
              <a className="btn btn-sm" href="/docs">
                <BookOpen size={14} /> 接入文档
              </a>
            </div>
          </div>
          <div className="natfrp-moon-chip"><CharacterMoon /></div>
        </div>
        <div className="n-desc-list">
          <div className="n-desc-item">
            <span>本月已用 / 总额度</span>
            <b>{state.used.toLocaleString()} / {state.quota.toLocaleString()} 单{bonus > 0 ? `（含签到 +${bonus}）` : ''}</b>
          </div>
          <div className="n-desc-item">
            <span>已配置资源</span>
            <b>{state.apps.length} / {state.max_apps} 应用 · {state.shops.length} / {state.max_shops} 店铺</b>
          </div>
        </div>
      </section>

      <CheckinCard state={state} refresh={refresh} />
    </div>

    <div className="sp-columns">
      <section className="card sp-recent">
        <div className="sp-between">
          <h2>最近订单</h2>
          <a href="/dashboard/orders" onClick={go('/dashboard/orders')}>全部订单 <ArrowUpRight size={14} /></a>
        </div>
        {orders.length ? orders.slice(0, 5).map(order => <div className="sp-order" key={order.trade_no}>
          <span className="natfrp-dot" data-tone={statusTone(order.state)} aria-hidden="true" />
          <div><b>{order.name || order.out_trade_no}</b><small>{order.trade_no}</small></div>
          <span style={{ fontWeight: 500 }}>¥ {order.money}</span>
          <span className="badge" data-tone={statusTone(order.state)}>{statuses[order.state] ?? order.state}</span>
        </div>) : <div className="sp-center">
          <ReceiptText size={28} style={{ color: 'var(--muted)' }} />
          <b>暂无订单</b>
          <a className="btn primary btn-sm" href={state.apps.length ? '/docs' : '/dashboard/apps'}
            onClick={go(state.apps.length ? '/docs' : '/dashboard/apps')}>
            {state.apps.length ? '查看接入文档' : '创建应用'} <ArrowUpRight size={14} />
          </a>
        </div>}
      </section>
      <Usage state={state} refresh={refresh} pathname={pathname} navigate={navigate} />
    </div>
    {agentOrigin && <AgentGuideDialog apps={state.apps} origin={agentOrigin} close={() => setAgentOrigin(null)} />}
  </div>
}

function Billing(props: PageProps) {
  return <Subscription {...props}><Usage {...props} showCheckin /></Subscription>
}

function Account({ state, navigate }: PageProps) {
  const bonus = state.bonus_quota ?? state.checkin?.month_bonus ?? 0
  return <section className="card stack sp-account">
    <h2>账户信息</h2>
    <div className="sp-between"><span className="muted">登录邮箱</span><b>{state.email}</b></div>
    <div className="sp-between"><span className="muted">当前套餐</span>
      <a href="/dashboard/billing" onClick={e => { if (navigate) { e.preventDefault(); navigate('/dashboard/billing') } }}>
        {planName(state)} · {expiry(state)} <ArrowUpRight size={14} />
      </a>
    </div>
    <div className="sp-between"><span className="muted">本月订单额度</span>
      <span>{state.used.toLocaleString()} / {state.quota.toLocaleString()} 单{bonus > 0 ? `（含签到 +${bonus.toLocaleString()}）` : ''}</span>
    </div>
    <div className="sp-between"><span>账户安全</span><a className="btn" href="/forgot">重置密码</a></div>
    <div className="sp-between"><span>当前会话</span><Logout /></div>
  </section>
}

function Dashboard() {
  const { theme, toggle } = useTheme()
  const [loc, setLoc] = useState(() => ({ pathname: normalizePath(location.pathname), search: location.search }))
  const { pathname, search } = loc
  const [mobileOpen, setMobileOpen] = useState(false)
  const [openMenu, setOpenMenu] = useState<'service' | 'user' | null>(null)
  const [state, setState] = useState<State>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const pending = useRef<Promise<void> | null>(null)
  const navRef = useRef<HTMLElement>(null)

  const current = routes.find(([suffix]) => pathname === `/dashboard${suffix}`)
  const inService = serviceRoutes.some(item => item.path === pathname)

  function navigate(to: string) {
    const url = new URL(to, location.origin)
    const nextPath = normalizePath(url.pathname)
    if (url.pathname + url.search !== location.pathname + location.search) {
      history.pushState(null, '', url.pathname + url.search)
    }
    setLoc({ pathname: nextPath, search: url.search })
    setMobileOpen(false)
    setOpenMenu(null)
    window.scrollTo({ top: 0, behavior: 'smooth' })
  }

  function refresh() {
    if (pending.current) return pending.current
    setLoading(true)
    setError('')
    pending.current = api<State>('/cloud/state').then(setState)
      .catch(error => setError(message(error)))
      .finally(() => {
        pending.current = null
        setLoading(false)
      })
    return pending.current
  }

  async function doLogout() {
    try {
      await api('/cloud/logout', {})
      location.replace('/login')
    } catch (err) {
      toast.error(message(err))
    }
  }

  useEffect(() => {
    document.title = `${current?.[1] ?? '页面不存在'} · SelenPay Cloud`
  }, [current])

  useEffect(() => {
    void refresh()
    const onPop = () => setLoc({ pathname: normalizePath(location.pathname), search: location.search })
    const onRestore = (event: PageTransitionEvent) => { if (event.persisted) void refresh() }
    const onDocClick = (event: MouseEvent) => {
      if (navRef.current && !navRef.current.contains(event.target as Node)) setOpenMenu(null)
    }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') { setOpenMenu(null); setMobileOpen(false) } }
    window.addEventListener('popstate', onPop)
    window.addEventListener('pageshow', onRestore)
    document.addEventListener('click', onDocClick)
    document.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('popstate', onPop)
      window.removeEventListener('pageshow', onRestore)
      document.removeEventListener('click', onDocClick)
      document.removeEventListener('keydown', onKey)
    }
  }, [])

  const Page = current?.[3]
  const initial = state?.email?.[0] ?? 'S'
  const linkProps = (href: string) => ({
    href,
    onClick: (e: React.MouseEvent<HTMLAnchorElement>) => {
      if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return
      e.preventDefault()
      navigate(href)
    },
  })

  return <div className="sp-app">
    <header className="natfrp-header" ref={navRef}>
      <div className="natfrp-nav">
        <div className="natfrp-nav-left">
          <button type="button" className="btn icon-btn sp-menu-btn"
            aria-label="打开导航菜单" onClick={() => setMobileOpen(v => !v)}>
            <Menu size={17} />
          </button>
          <Brand />
        </div>

        <nav className="natfrp-nav-center" aria-label="主导航">
          <a className="n-menu-item" aria-current={pathname === '/dashboard' ? 'page' : undefined} {...linkProps('/dashboard')}>
            <Home size={15} /> 首页
          </a>

          <div className="n-dropdown-wrap"
            onMouseEnter={() => setOpenMenu('service')}
            onMouseLeave={() => setOpenMenu(m => m === 'service' ? null : m)}>
            <button type="button" className="n-menu-item" data-active={inService}
              aria-expanded={openMenu === 'service'}
              onClick={() => setOpenMenu(m => m === 'service' ? null : 'service')}>
              <Layers size={15} /> 服务 <ChevronDown size={14} className="n-menu-chevron" />
            </button>
            {openMenu === 'service' && <div className="n-dropdown-menu" role="menu">
              {serviceRoutes.map(item => {
                const Icon = item.icon
                return <a key={item.path} className="n-dropdown-item" role="menuitem"
                  aria-current={pathname === item.path ? 'page' : undefined} {...linkProps(item.path)}>
                  <Icon size={15} /> {item.label}
                </a>
              })}
            </div>}
          </div>

          <a className="n-menu-item" aria-current={pathname === '/dashboard/billing' ? 'page' : undefined} {...linkProps('/dashboard/billing')}>
            <CreditCard size={15} /> 套餐
          </a>
          <a className="n-menu-item" aria-current={pathname === '/dashboard/settings' ? 'page' : undefined} {...linkProps('/dashboard/settings')}>
            <User size={15} /> 用户
          </a>
          <a className="n-menu-item" href="/docs">
            <HelpCircle size={15} /> 帮助
          </a>
        </nav>

        <div className="natfrp-nav-right">
          <ThemeToggle theme={theme} onToggle={toggle} />
          <button type="button" className="btn icon-btn" aria-label="刷新数据" title="刷新数据"
            disabled={loading} onClick={() => void refresh()}>
            <RefreshCw size={15} className={loading ? 'spin' : ''} />
          </button>
          <div className="n-dropdown-wrap">
            <button type="button" className="natfrp-user-btn"
              aria-expanded={openMenu === 'user'}
              onClick={() => setOpenMenu(m => m === 'user' ? null : 'user')}>
              <span className="natfrp-user-email">{state?.email ?? '账户'}</span>
              <span className="natfrp-avatar" aria-hidden="true">{initial}</span>
            </button>
            {openMenu === 'user' && <div className="n-dropdown-menu align-right" role="menu">
              <a className="n-dropdown-item" role="menuitem" {...linkProps('/dashboard/settings')}>
                <Settings size={15} /> 账户设置
              </a>
              <a className="n-dropdown-item" role="menuitem" {...linkProps('/dashboard/billing')}>
                <CreditCard size={15} /> 套餐与用量
              </a>
              <button type="button" className="n-dropdown-item" role="menuitem" onClick={() => { setOpenMenu(null); void refresh() }}>
                <RefreshCw size={15} /> 刷新数据
              </button>
              <div className="n-dropdown-divider" />
              <button type="button" className="n-dropdown-item danger" role="menuitem" onClick={() => void doLogout()}>
                <LogOut size={15} /> 退出登录
              </button>
            </div>}
          </div>
        </div>
      </div>
    </header>

    <div className="sp-mobile-drawer" data-open={mobileOpen}>
      <div className="sp-mobile-scrim" onClick={() => setMobileOpen(false)} aria-hidden="true" />
      <div className="sp-mobile-panel" aria-label="移动端导航">
        <div className="sp-between">
          <Brand />
          <button type="button" className="btn icon-btn" aria-label="关闭菜单" onClick={() => setMobileOpen(false)}>
            <X size={16} />
          </button>
        </div>
        <hr />
        <nav>
          {routes.map(([suffix, label, Icon]) => {
            const href = `/dashboard${suffix}`
            return <a key={suffix} aria-current={pathname === href ? 'page' : undefined} {...linkProps(href)}>
              <Icon size={16} /> {label}
            </a>
          })}
          <a href="/docs"><HelpCircle size={16} /> 接入文档</a>
        </nav>
        <div style={{ marginTop: 'auto' }}><Logout /></div>
      </div>
    </div>

    <main className="natfrp-container">
      {error && <p role="alert" style={{ marginBottom: 16 }}>{error}，请刷新重试。</p>}
      {!Page ? <div className="sp-center">
        <b>页面不存在</b>
        <a className="btn primary" {...linkProps('/dashboard')}>返回首页</a>
      </div>
        : state ? <div key={pathname} className="sp-view">
          <Page state={state} refresh={refresh} pathname={pathname} search={search} navigate={navigate} />
        </div>
        : loading && <div className="sp-center" role="status">正在加载控制台…</div>}
      <SiteFooter />
    </main>
    <ToastHost />
  </div>
}

applyTheme(getInitialTheme())
const initialPath = normalizePath(location.pathname)
createRoot(document.getElementById('root')!).render(
  /^\/dashboard(\/|$)/.test(initialPath) ? <Dashboard /> : <Public />,
)
