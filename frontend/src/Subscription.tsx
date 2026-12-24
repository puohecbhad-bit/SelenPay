import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { ArrowUpRight, RefreshCw } from 'lucide-react'
import { api, type PageProps } from './api'
import { toast } from './theme'
import { statusTone } from './ui'
import './subscription.css'

export const plans = [
  { id: 'free', name: 'Free', quota: 30, apps: 1, shops: 1 },
  { id: 'starter', name: 'Starter', quota: 1000, apps: 3, shops: 2 },
  { id: 'pro', name: 'Pro', quota: 10000, apps: 10, shops: 10 },
  { id: 'business', name: 'Business', quota: 50000, apps: 50, shops: 30 },
] as const

type PaidPlan = Exclude<typeof plans[number]['id'], 'free'>
const methods = { alipay: '支付宝', wxpay: '微信支付' }
const statuses = {
  creating: '创建中', pending: '待支付', unknown: '待核实',
  paid: '已支付', expired: '已过期', failed: '失败',
}

type SubscriptionOrder = {
  trade_no: string
  plan: PaidPlan
  method: keyof typeof methods
  money: string
  pay_amount: string
  fee: string
  state: keyof typeof statuses
  created: number
  checkout?: string
}

type SubscriptionData = {
  enabled: boolean
  prices: Record<PaidPlan, number>
  days: number
  orders: SubscriptionOrder[]
}

const title = (id: string) => plans.find(plan => plan.id === id)?.name ?? id
const amount = (value: string) => value ? `¥${value.replace(/\.00$/, '')}` : '—'
const validPrice = (value?: number) => value !== undefined && Number.isSafeInteger(value) && value > 0

function checkoutPath(order: SubscriptionOrder) {
  if (order.state === 'pending' && order.checkout && /^\/cashier\/[A-Za-z0-9_-]+$/.test(order.checkout)) {
    return order.checkout
  }
}

export default function Subscription({ state, refresh, children }: PageProps & { children: ReactNode }) {
  const [data, setData] = useState<SubscriptionData>()
  const [loading, setLoading] = useState(true)
  const [failure, setFailure] = useState('')
  const [action, setAction] = useState<'subscribe' | 'redeem' | 'checkout'>()
  const [notice, setNotice] = useState('')
  const [code, setCode] = useState('')
  const [redemption, setRedemption] = useState('')
  const [plan, setPlan] = useState<PaidPlan>(state.plan === 'pro' || state.plan === 'business' ? state.plan : 'starter')
  const [method, setMethod] = useState<keyof typeof methods>('alipay')
  const locked = useRef(false)
  const revision = useRef(0)

  useEffect(() => {
    const request = ++revision.current
    setLoading(true)
    setFailure('')
    api<SubscriptionData>('/cloud/subscription').then(result => {
      if (revision.current === request) setData(result)
    }).catch(error => {
      if (revision.current === request) setFailure(error.message)
    }).finally(() => {
      if (revision.current === request) setLoading(false)
    })
    return () => { revision.current++ }
  }, [state])

  useEffect(() => {
    function restore(event: PageTransitionEvent) {
      if (event.persisted) {
        locked.current = false
        setAction(undefined)
        setLoading(true)
      }
    }
    window.addEventListener('pageshow', restore)
    return () => window.removeEventListener('pageshow', restore)
  }, [])

  const orders = data?.orders ?? []
  const active = orders.find(checkoutPath) ?? orders.find(order =>
    order.state === 'pending' || (['creating', 'unknown'].includes(order.state) && order.created + 900 > Date.now() / 1000),
  )
  const busy = loading || !!action
  const price = data?.prices[plan]
  const canBuy = data?.enabled && validPrice(price) && !active && !busy && !failure
  function confirmPlan(target: PaidPlan) {
    return state.plan === 'free' || state.plan === target || window.confirm(
      `确认从 ${title(state.plan)} 切换到 ${title(target)}？\n付款成功后新套餐立即生效，当前套餐的剩余时长不会结转。`,
    )
  }

  function resume(order: SubscriptionOrder) {
    const path = checkoutPath(order)
    if (!path || locked.current || busy || failure || !confirmPlan(order.plan)) return
    locked.current = true
    setAction('checkout')
    location.assign(path)
  }

  async function subscribe() {
    if (locked.current || !canBuy || !confirmPlan(plan)) return
    locked.current = true
    setAction('subscribe')
    setNotice('')
    try {
      const order = await api<SubscriptionOrder>('/cloud/subscribe', { plan, method })
      revision.current++
      setLoading(false)
      const path = checkoutPath(order)
      if (path && order.plan === plan && order.method === method) {
        setAction('checkout')
        location.assign(path)
        return
      }
      setData(previous => previous && {
        ...previous, orders: [order, ...previous.orders.filter(item => item.trade_no !== order.trade_no)],
      })
      setNotice(`订单 ${order.trade_no} · ${statuses[order.state]}`)
      if (order.state === 'paid') await refresh()
    } catch (error) {
      revision.current++
      setLoading(false)
      const msg = (error as Error).message
      setFailure(`${msg}。请先刷新订单，确认结果后再操作。`)
      toast.error(msg)
    }
    locked.current = false
    setAction(undefined)
  }

  async function redeem(event: FormEvent) {
    event.preventDefault()
    if (busy || locked.current || !code.trim()) return
    locked.current = true
    setAction('redeem')
    setRedemption('')
    try {
      const result = await api<{ msg: string }>('/cloud/redeem', { code: code.trim() })
      const msg = result.msg || '兑换成功'
      setCode('')
      setRedemption(msg)
      toast.success(msg)
      await refresh()
    } catch (error) {
      const msg = (error as Error).message
      setRedemption(msg)
      toast.error(msg)
    } finally {
      locked.current = false
      setAction(undefined)
    }
  }

  return <div className="stack subscription">
    <section className="card stack">
      <div className="sp-between">
        <h2>选择套餐</h2>
        <small>付费套餐每期 {data?.days ?? 30} 天，不自动续费</small>
      </div>
      <div className="plan-grid">
        {plans.map(option => {
          const free = option.id === 'free'
          const cost = free ? undefined : data?.prices[option.id]
          const selected = option.id === (active?.plan ?? (data?.enabled ? plan : state.plan))
          return <button type="button" key={option.id} className="plan-option"
            aria-pressed={selected} disabled={free || busy || !!active || !data?.enabled || !validPrice(cost)}
            onClick={() => { if (option.id !== 'free') setPlan(option.id) }}>
            <span className="sp-between"><b>{option.name}</b>
              {option.id === state.plan && <span className="badge">当前</span>}
            </span>
            <strong>{free ? '免费' : validPrice(cost) ? `¥${cost}` : '—'}</strong>
            <small>{option.quota.toLocaleString()} 单 / 月</small>
            <small>{option.apps} 个应用 · {option.shops} 家店铺</small>
          </button>
        })}
      </div>
      <p className="muted">有效期内同档续费从原到期日顺延。换档付款后立即生效，原套餐剩余时长不结转。</p>
    </section>
    <div className="sp-columns">
      <section className="card stack">
        <h2>{active ? '未完成订单' : '购买与续费'}</h2>
        {loading && <p role="status">正在读取套餐和订单…</p>}
        {failure && <div className="sp-between">
          <p role="alert">{failure}</p>
          <button className="btn" disabled={busy} onClick={refresh}>刷新订单</button>
        </div>}
        {active ? <>
          <div className="sp-between">
            <b>{title(active.plan)} · {methods[active.method]}</b>
            <span className="badge" data-tone={statusTone(active.state)}>{statuses[active.state]}</span>
          </div>
          <small>订单号 {active.trade_no}</small>
          <div>本金 {amount(active.money)} · 渠道手续费 {amount(active.fee)} · 实付 {amount(active.pay_amount)}</div>
          {checkoutPath(active)
            ? <button className="btn primary" disabled={busy || !!failure} onClick={() => resume(active)}>继续支付 <ArrowUpRight /></button>
            : <p className="muted">请刷新订单确认状态。若已扣款，请勿重复付款。</p>}
        </> : data?.enabled ? <>
          <div className="sp-between"><b>{title(plan)} · {data.days} 天</b>
            <strong>套餐本金 {validPrice(price) ? `¥${price}` : '—'}</strong>
          </div>
          <div className="row" role="group" aria-label="支付方式">
            {(['alipay', 'wxpay'] as const).map(id =>
              <button key={id} className="btn" aria-pressed={method === id} disabled={busy}
                onClick={() => setMethod(id)}>{methods[id]}</button>)}
          </div>
          <button className="btn primary" disabled={!canBuy} onClick={subscribe}>
            {action === 'subscribe' ? '正在创建订单…' : action === 'checkout' ? '正在打开收银台…'
              : `${state.plan === plan ? '续费' : '购买'} ${title(plan)} · ${methods[method]}`}
          </button>
        </> : data && <p>在线购买暂未开启。</p>}
        <small>相关支付渠道可能另收渠道手续费，最终实付金额以收银台为准。SelenPay Cloud 只提供套餐支付接入，不经手商户业务资金。</small>
        {notice && <p role="status">{notice}</p>}
      </section>
      {children}
    </div>
    <section className="card stack">
      <div className="sp-between">
        <h2>套餐订单</h2>
        <button className="btn" disabled={busy} onClick={() => { setNotice(''); void refresh() }}><RefreshCw />刷新</button>
      </div>
      {orders.some(order => order.state === 'unknown') && <small>有订单待核实。若已扣款，请勿重复付款，请凭订单号联系管理员核实。</small>}
      {orders.length ? <div className="table-wrap"><table>
        <thead><tr><th>订单号 / 创建时间</th><th>套餐 / 支付方式</th><th>本金</th><th>渠道手续费</th><th>实付</th><th>状态</th></tr></thead>
        <tbody>{orders.map(order => <tr key={order.trade_no}>
          <td>{order.trade_no}<small>{new Date(order.created * 1000).toLocaleString('zh-CN')}</small></td>
          <td>{title(order.plan)}<small>{methods[order.method]}</small></td>
          <td>{amount(order.money)}</td><td>{amount(order.fee)}</td><td>{amount(order.pay_amount)}</td>
          <td>{checkoutPath(order)
            ? <button className="btn" disabled={busy || !!failure} onClick={() => resume(order)}>待支付 · 继续支付</button>
            : <span className="badge" data-tone={statusTone(order.state)}>{statuses[order.state]}</span>}</td>
        </tr>)}</tbody>
      </table></div> : data && !loading && !failure && <p className="muted">暂无套餐订单</p>}
    </section>
    <details className="card">
      <summary>使用套餐兑换码</summary>
      <form className="stack sp-redeem" onSubmit={redeem}>
        <label>兑换码<input required autoComplete="off" disabled={busy} value={code}
          onChange={event => setCode(event.target.value)} placeholder="输入套餐兑换码" /></label>
        <button className="btn primary" disabled={!code.trim() || busy}>{action === 'redeem' ? '兑换中…' : '确认兑换'}</button>
        {redemption && <p role="status">{redemption}</p>}
      </form>
    </details>
  </div>
}
