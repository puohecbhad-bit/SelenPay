import { byId, states, method, yuan, request } from './common.js'

const token = location.pathname.match(/^\/cashier\/([^/]+)\/?$/)?.[1]
const link = byId('go')
const qr = byId('qr')
const notes = {
  creating: '正在生成支付信息，请稍候。',
  unknown: '交易状态待核实，请勿重复付款。',
  pending: '请核对实付金额后付款。',
  expired: '请勿继续付款。如已付款，请刷新状态或联系商户。',
  failed: '请返回商户核实订单。',
  paid: '已确认支付，订单处理进度请在商户页面查看。'
}
let order
let polling
let loading = false

function hideActions() {
  byId('payment').hidden = link.hidden = true
  link.removeAttribute('href')
  qr.removeAttribute('src')
}

function showLink(url, text) {
  link.hidden = true
  link.removeAttribute('href')
  if (!URL.canParse(url) || !['https:', 'http:'].includes(new URL(url).protocol)) return
  link.href = url
  link.textContent = text
  link.hidden = false
}

function tick() {
  if (order?.state !== 'pending') return
  const seconds = Math.ceil(order.expires - Date.now() / 1000)
  if (!(seconds > 0)) {
    hideActions()
    byId('status').textContent = '支付时间已结束'
    byId('note').textContent = notes.expired
    return
  }
  const minutes = Math.floor(seconds / 60)
  byId('timer').textContent = `剩余支付时间　${minutes}:${String(seconds % 60).padStart(2, '0')}`
}

function render() {
  const { state, type } = order
  const status = byId('status')
  if (status.dataset.state !== state && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
    status.animate([{ opacity: .3, transform: 'translateY(5px)' }, { opacity: 1, transform: 'none' }], 240)
  }
  status.textContent = states.get(state) ?? '待核实'
  status.dataset.state = state
  byId('note').textContent = notes[state] ?? notes.unknown
  byId('summary').hidden = false
  byId('amount').textContent = yuan(order.pay_amount)
  byId('product').textContent = order.name
  byId('money').textContent = yuan(order.money)
  byId('fee').textContent = yuan(order.fee)
  byId('method').textContent = method(type)
  byId('out').textContent = order.out_trade_no || '—'
  byId('trade').textContent = order.trade_no || '—'
  if (state !== 'pending' || !order.pay_amount) {
    hideActions()
    if (state === 'paid') {
      if (order.subscription) byId('note').textContent = '付款已确认，套餐已生效。'
      showLink(order.return_url, order.subscription ? '返回套餐与用量' : '返回商户')
    }
    if (state === 'pending') byId('note').textContent = '正在核实实付金额，请稍候。'
    return
  }
  byId('payment').hidden = false
  byId('scan').hidden = !order.qr
  if (order.qr && !qr.hasAttribute('src')) {
    qr.hidden = false
    qr.src = `/qr/${token}`
    byId('instructions').textContent = `使用${type === 'wxpay' ? '微信' : method(type)}扫码付款`
  }
  showLink(order.checkout, `前往${method(type)}付款　→`)
  if (!order.qr && link.hidden) byId('note').textContent = '暂时无法获取付款入口，请稍后刷新。'
  tick()
}

async function verify(manual = false) {
  if (loading || !token) return
  if (manual) byId('verify').setAttribute('aria-busy', 'true')
  clearTimeout(polling)
  loading = byId('verify').disabled = true
  try {
    order = await request(`/checkout/${token}`)
    byId('error').textContent = ''
    render()
  } catch (error) {
    hideActions()
    order = null
    byId('status').textContent = '暂时无法确认订单'
    byId('note').textContent = '如已付款，请勿重复支付。'
    byId('error').textContent = error.message
  } finally {
    byId('verify').removeAttribute('aria-busy')
    loading = byId('verify').disabled = false
    if (!document.hidden && !['paid', 'expired', 'failed'].includes(order?.state)) {
      const elapsed = order?.expires ? 900 - (order.expires - Date.now() / 1000) : 0
      const delay = !order ? 8000 : elapsed >= 300 ? 4000 : elapsed >= 120 ? 2500 : 1500
      polling = setTimeout(verify, delay)
    }
  }
}

qr.onerror = () => {
  qr.hidden = true
  byId('instructions').textContent = '二维码加载失败，请刷新支付状态。'
}
byId('verify').onclick = () => {
  if (qr.hidden) qr.removeAttribute('src')
  verify(true)
}
document.addEventListener('visibilitychange', () => {
  if (document.hidden) clearTimeout(polling)
  else verify()
})
if (token) {
  setInterval(tick, 1000)
  verify()
} else {
  byId('status').textContent = '收银台链接无效'
  byId('verify').hidden = true
}
