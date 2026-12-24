import { useEffect, useState, type FormEvent } from 'react'
import { ChevronLeft, ChevronRight, Download, ReceiptText, Search, Webhook } from 'lucide-react'
import { api, type Log, type Order, type PageProps } from './api'
import { toast } from './theme'
import { statusTone, statuses } from './ui'
import './orders.css'

const notifications: Record<string, string> = {
  waiting: '待通知', pending: '待通知', sending: '发送中', failed: '通知失败', retry: '等待重试', success: '通知成功',
}
const reasons: Record<string, string> = {
  invalid_destination: '回调地址无效或未获授权', invalid_key: '应用密钥不可用',
  invalid_request: '无法创建回调请求', network_error: '网络请求失败',
  http_error: '服务器返回非 2xx 状态码', read_error: '读取响应失败',
  invalid_ack: '响应未按要求返回 success', success: '商户已确认',
}
const reasonText = (log: Log) => reasons[log.reason] || (log.success ? '商户已确认' : '未知失败原因')
const method = (type: string) => type === 'wxpay' ? '微信支付' : type === 'alipay' ? '支付宝' : '其他'
const timestamp = (seconds: number) => new Date(seconds * 1000).toLocaleString('zh-CN', {
  timeZone: 'Asia/Shanghai', hour12: false,
})

function csvCell(value: string | number) {
  const text = String(value ?? '').replace(/[\u0000-\u001f\u007f]/g, ' ')
  const prefix = /^\s*[=+\-@＝＋－＠]/u.test(text) ? "'" : ''
  return `"${prefix}${text.replaceAll('"', '""')}"`
}

function mask(value: string) {
  return value.length > 4 ? `****${value.slice(-4)}` : '****'
}

function exportPage(logs: boolean, data: { orders: Order[]; logs: Log[] }, page: number) {
  const rows = logs ? [
    ['网关订单号（脱敏）', '回调时间（UTC+8）', '尝试次数', '结果', 'HTTP 状态码', '耗时（毫秒）', '原因'],
    ...data.logs.map(log => [mask(log.trade_no), timestamp(log.created), log.attempt,
      log.success ? '成功' : '失败', log.status || '—', log.elapsed_ms, reasonText(log)]),
  ] : [
    ['网关订单号（脱敏）', '商户订单号（脱敏）', '创建时间（UTC+8）', '支付方式', '支付状态', '实付（元）', '本金（元）', '费用（元）', '回调状态'],
    ...data.orders.map(order => [mask(order.trade_no), mask(order.out_trade_no), timestamp(order.created),
      method(order.type), statuses[order.state] || '未知', order.pay_amount, order.money, order.fee,
      notifications[order.notify] || '未知']),
  ]
  const csv = rows.map(row => row.map(csvCell).join(',')).join('\r\n')
  const link = document.createElement('a')
  link.href = URL.createObjectURL(new Blob(['\uFEFF', csv], { type: 'text/csv;charset=utf-8' }))
  link.download = `${logs ? '回调日志' : '订单记录'}-脱敏-第${page}页.csv`
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

function LogTable({ rows, navigate }: { rows: Log[]; navigate?: (path: string) => void }) {
  return <table>
    <thead><tr><th>网关订单号</th><th>回调时间</th><th>尝试</th><th>结果</th><th>HTTP</th><th>耗时</th><th>原因</th></tr></thead>
    <tbody>{rows.map(log => <tr key={`${log.trade_no}-${log.attempt}`}>
      <td><a href={`/dashboard/orders?q=${encodeURIComponent(log.trade_no)}`} onClick={e => {
        if (navigate) { e.preventDefault(); navigate(`/dashboard/orders?q=${encodeURIComponent(log.trade_no)}`) }
      }}>{log.trade_no}</a></td>
      <td>{timestamp(log.created)}</td>
      <td>第 {log.attempt} 次</td>
      <td><span className="badge" data-tone={log.success ? 'success' : 'error'}>{log.success ? '成功' : '失败'}</span></td>
      <td>{log.status || '—'}</td>
      <td>{log.elapsed_ms} ms</td>
      <td className="log-reason">{reasonText(log)}</td>
    </tr>)}</tbody>
  </table>
}

function OrderTable({ rows, state, busy, act, navigate }: {
  rows: Order[]; state: PageProps['state']; busy: string; act: (order: Order) => void; navigate?: (path: string) => void
}) {
  return <table>
    <thead><tr><th>商品 / 创建时间</th><th>网关单号 / 商户单号</th><th>支付</th><th>实付 / 本金 / 费用</th><th>回调</th><th>应用 / 店铺</th><th>操作</th></tr></thead>
    <tbody>{rows.map(order => <tr key={order.trade_no}>
      <td><span className="order-name">{order.name}</span><small>{timestamp(order.created)}</small></td>
      <td>{order.trade_no}<small>{order.out_trade_no}</small></td>
      <td><span className="badge" data-tone={statusTone(order.state)}>{statuses[order.state] ?? order.state}</span>
        <small>{method(order.type)}</small></td>
      <td>¥ {order.pay_amount || '—'}<small>¥ {order.money} / ¥ {order.fee || '—'}</small></td>
      <td><a className="notify-link" href={`/dashboard/webhooks?q=${encodeURIComponent(order.trade_no)}`} onClick={e => {
        if (navigate) { e.preventDefault(); navigate(`/dashboard/webhooks?q=${encodeURIComponent(order.trade_no)}`) }
      }}><span className="badge" data-tone={statusTone(order.notify)}>{notifications[order.notify] || order.notify || '查看日志'}</span></a></td>
      <td>{state.apps.find(app => app.pid === order.pid)?.name || order.pid}
        <small>{state.shops.find(shop => shop.id === order.shop)?.name || order.shop || '—'}</small></td>
      <td><button className="btn" disabled={!!busy || order.state === 'creating'} onClick={() => act(order)}>
        {busy === order.trade_no ? '处理中…' : order.state === 'paid' ? '重发通知' : '主动查单'}
      </button></td>
    </tr>)}</tbody>
  </table>
}

export default function Orders({ state, refresh, pathname, search: searchParam, navigate }: PageProps) {
  const logs = (pathname ?? location.pathname).replace(/\/+$/, '').endsWith('/webhooks')
  const query = new URLSearchParams(searchParam ?? location.search).get('q') || ''
  const [input, setInput] = useState(query)
  const [filter, setFilter] = useState({ page: 1, q: query })
  const [data, setData] = useState<{ orders: Order[]; logs: Log[] }>()
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState('')
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const { page, q } = filter
  useEffect(() => {
    setInput(query)
    setFilter({ page: 1, q: query })
  }, [query])
  useEffect(() => {
    let active = true
    setData(undefined)
    setFailure('')
    api(`/cloud/${logs ? 'logs' : 'orders'}?page=${page}&q=${encodeURIComponent(q)}`)
      .then(data => { if (active) setData(data) })
      .catch(error => { if (active) setFailure(error.message) })
    return () => { active = false }
  }, [state, filter, logs])

  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const value = input.trim()
    setFilter({ page: 1, q: value })
    setMessage('')
    setError('')
    if (navigate) {
      const base = pathname ?? location.pathname
      navigate(value ? `${base}?q=${encodeURIComponent(value)}` : base)
    }
  }
  async function act(order: Order) {
    const paid = order.state === 'paid'
    if (paid && !confirm(`确认重发订单 ${order.trade_no} 的支付通知？请确保业务端已做幂等处理。`)) return
    setBusy(order.trade_no)
    setMessage('')
    setError('')
    try {
      const result = await api(`/cloud/${paid ? 'resend' : 'check'}`, { trade_no: order.trade_no })
      const text = `${order.trade_no} · ${result.msg}`
      setMessage(text)
      toast.success(text)
    } catch (error) {
      const text = (error as Error).message
      setError(text)
      toast.error(text)
    } finally {
      await refresh()
      setBusy('')
    }
  }

  const count = logs ? data?.logs.length : data?.orders.length
  const go = (to: string) => (e: React.MouseEvent<HTMLAnchorElement>) => {
    if (navigate && to.startsWith('/dashboard')) { e.preventDefault(); navigate(to) }
  }
  return <div className="stack">
    <div className="sp-between">
      <div className="n-tabs-rail" role="tablist" aria-label="记录切换">
        <a href="/dashboard/orders" role="tab" aria-selected={!logs} onClick={go('/dashboard/orders')}>
          <ReceiptText size={15} /> 订单记录
        </a>
        <a href="/dashboard/webhooks" role="tab" aria-selected={logs} onClick={go('/dashboard/webhooks')}>
          <Webhook size={15} /> 回调日志
        </a>
      </div>
      <small className="muted">{logs ? 'UTC+8' : '待核实订单请勿换号重下 · UTC+8'}</small>
    </div>
    <section className="card stack order-list">
    <form onSubmit={search} className="row">
      <input name="q" type="search" value={input} onChange={e => setInput(e.target.value)} aria-label="订单号"
        placeholder={logs ? '精确输入网关订单号' : '精确输入网关订单号或商户订单号'} />
      <button className="btn primary" disabled={!!busy}><Search />查询</button>
      <button type="button" className="btn" disabled={!count || !!busy}
        onClick={() => { if (data) { exportPage(logs, data, page); toast.info('已导出当前页脱敏 CSV') } }}><Download />导出当前页脱敏 CSV</button>
      {q && <a href={pathname ?? location.pathname} onClick={e => {
        e.preventDefault()
        setInput('')
        setFilter({ page: 1, q: '' })
        if (navigate) navigate(pathname ?? location.pathname)
      }}>清除</a>}
    </form>
    {message && <div role="status">{message}</div>}
    {error && <div role="alert">{error}</div>}
    {failure ? <div className="row" role="alert">{failure}<button className="btn" onClick={() => setFilter({ ...filter })}>重试</button></div>
      : !data ? <div className="sp-center" role="status">加载中…</div>
      : !count ? <div className="sp-center"><Search /><h2>{q ? '未找到匹配记录' : '暂无记录'}</h2></div>
      : <div className="table-wrap">{logs ? <LogTable rows={data.logs} navigate={navigate} />
        : <OrderTable rows={data.orders} state={state} busy={busy} act={act} navigate={navigate} />}</div>}
    <div className="sp-between">
      <small>第 {page} 页 · 每页 50 条</small>
      <div className="row">
        <button className="btn" disabled={!!busy || page === 1} onClick={() => setFilter({ q, page: page - 1 })}><ChevronLeft />上一页</button>
        <button className="btn" disabled={!!busy || count !== 50} onClick={() => setFilter({ q, page: page + 1 })}>下一页<ChevronRight /></button>
      </div>
    </div>
  </section>
  </div>
}
