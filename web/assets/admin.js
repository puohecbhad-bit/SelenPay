import { byId, states, method, yuan, request } from './common.js'

let state
let view = 'orders'
let editing
let busy = false
const form = byId('record')
const fields = form.elements
const editor = byId('editor')
const result = byId('result')
const notifications = new Map([['waiting', '待通知'], ['retry', '重试中'], ['success', '通知成功']])
const metrics = [
  ['total', '已支付总额', yuan], ['fee', '手续费', yuan],
  ['count', '订单数'], ['paid', '已支付'], ['retry', '通知重试'], ['unknown', '待核实']
]

function element(tag, text, className) {
  const node = document.createElement(tag)
  if (text != null) node.textContent = text
  if (className) node.className = className
  return node
}

function action(text, handler, disabled = false) {
  const button = element('button', text)
  button.disabled = disabled
  if (disabled) button.title = '演示数据仅供查看'
  else button.onclick = handler
  return button
}

function group(...children) {
  const container = element('div', null, 'actions')
  container.append(...children)
  return container
}

function pair(main, detail) {
  const container = element('div', null, 'pair')
  container.append(element('span', main || '—'))
  container.append(element('span', detail, 'sub'))
  container.title = [main, detail].filter(Boolean).join('\n')
  return container
}

function identity(item, main, detail) {
  const container = pair(main, detail)
  if (item.demo) container.prepend(element('span', '演示', 'tag'))
  return container
}

function orderCells(order) {
  const time = new Date(order.created * 1000).toLocaleString('zh-CN', { hour12: false })
  const status = pair(states.get(order.state), notifications.get(order.notify))
  status.dataset.state = order.state
  const controls = group(action('详情', () => showResult(order.demo ? '订单详情 · 演示' : '订单详情', [
    `网关订单号　${order.trade_no}`, `商户订单号　${order.out_trade_no}`, `商户 PID　${order.pid}`,
    `店铺　${order.shop || '—'}`, `上游单号　${order.upstream || '—'}`, `商品　${order.name}`,
    `支付方式　${method(order.type)}`, `订单金额　${yuan(order.money)}`, `手续费　${yuan(order.fee)}`,
    `实付金额　${yuan(order.pay_amount)}`, `状态　${states.get(order.state)} · ${notifications.get(order.notify)}`,
    `创建时间　${time}`
  ].join('\n'))))
  if (order.state === 'paid') controls.append(action('重发通知', event => operate('resend', order, event.currentTarget), order.demo))
  else if (order.upstream) controls.append(action('查单', event => operate('check', order, event.currentTarget), order.demo))
  return [
    identity(order, order.trade_no, time), pair(order.out_trade_no, `商户 ${order.pid}`),
    pair(order.name, `${method(order.type)} · ${order.shop || '—'}`),
    pair(yuan(order.pay_amount), `手续费 ${yuan(order.fee)}`),
    status, controls
  ]
}

const enabled = item => element('span', item.enabled ? '启用' : '停用', item.enabled ? 'badge active' : 'badge')
const views = {
  orders: {
    placeholder: '搜索订单号、商户、店铺或商品',
    headings: ['网关订单', '商户订单', '商品 / 渠道', '实付金额', '支付状态', '操作'],
    cells: orderCells
  },
  merchants: {
    name: '商户', placeholder: '搜索商户名称、PID 或域名',
    headings: ['商户 / PID', '回调域名', '支付方式', '状态', '操作'],
    cells: item => [
      identity(item, item.name, item.pid), item.domains?.join('、') || '—',
      item.methods?.map(method).join('、') || '—', enabled(item), action('编辑', () => edit(item), item.demo)
    ]
  },
  shops: {
    name: '店铺', placeholder: '搜索店铺、商品或 API 地址',
    headings: ['店铺 / ID', '商品 / API', '渠道 / 优先级', '费率 / 最低费用', '单笔 / 每日限额', '状态', '操作'],
    cells: item => [
      identity(item, item.name, item.id), pair(item.goods, item.base),
      pair(fields.channel.querySelector(`option[value="${CSS.escape(item.channel)}"]`)?.text, `优先级 ${item.priority}`),
      pair(`${item.rate}%`, yuan(item.minimum)), pair(yuan(item.single), yuan(item.daily)),
      enabled(item), group(action('编辑', () => edit(item), item.demo), action('探测', event => operate('probe', item, event.currentTarget), item.demo))
    ]
  }
}

function render() {
  const { headings, cells } = views[view]
  const query = byId('search').value.trim().toLowerCase()
  const filter = byId('filter').value
  const items = (state[view] ?? []).filter(item =>
    (!filter || item.state === filter) &&
    Object.values(item).some(value => String(value).toLowerCase().includes(query))
  )
  byId('count').textContent = items.length
  if (!items.length) {
    byId('list').replaceChildren(element('p', query || filter ? '没有匹配的记录' : '暂无记录', 'empty'))
    return
  }
  const table = element('table')
  table.className = view
  const head = table.createTHead().insertRow()
  for (const heading of headings) head.append(element('th', heading))
  const body = table.createTBody()
  for (const item of items) {
    const row = body.insertRow()
    cells(item).forEach((content, index) => {
      const cell = row.insertCell()
      cell.dataset.label = headings[index]
      cell.append(content)
    })
  }
  byId('list').replaceChildren(table)
}

function switchView(next) {
  view = next
  for (const button of document.querySelectorAll('[data-view]')) {
    button.setAttribute('aria-pressed', button.dataset.view === view)
    if (button.dataset.view === view) byId('current').textContent = byId('sectionName').textContent = button.textContent.trim()
  }
  byId('search').value = byId('filter').value = ''
  byId('search').placeholder = views[view].placeholder
  byId('filter').hidden = view !== 'orders'
  byId('add').hidden = view === 'orders'
  byId('add').textContent = `＋ 新增${views[view].name ?? ''}`
  render()
}

async function refresh(feedback = '') {
  try {
    state = await request('/admin/state')
  } catch (error) {
    if (error.status === 401) throw error
    throw new Error(feedback ? `${feedback}，列表刷新失败。${error.message}` : error.message)
  }
  byId('demo').hidden = !state.stats.demo && !Object.keys(views).some(key => state[key]?.some(item => item.demo))
  byId('stats').replaceChildren(...metrics.map(([key, label, format = String]) => {
    const card = element('div')
    const value = state.stats[key]
    card.append(element('span', label), element('strong', value == null ? '—' : format(value)))
    return card
  }))
  byId('updated').textContent = `更新于 ${new Date().toLocaleTimeString('zh-CN')}`
  byId('message').textContent = feedback
  render()
}

async function run(trigger, task) {
  if (busy) return
  busy = true
  const active = editor.open ? form : byId('login').hidden ? byId('dashboard') : byId('access')
  trigger?.setAttribute('aria-busy', 'true')
  active.inert = true
  active.setAttribute('aria-busy', 'true')
  for (const id of ['message', 'loginError', 'formError']) byId(id).textContent = ''
  try {
    await task()
  } catch (error) {
    if (error.status === 401 && !byId('dashboard').hidden) {
      location.replace('/admin')
      return
    }
    const target = editor.open ? 'formError' : byId('login').hidden ? 'message' : 'loginError'
    byId(target).textContent = error.message
    byId(target).scrollIntoView({ block: 'nearest' })
  } finally {
    trigger?.removeAttribute('aria-busy')
    active.inert = false
    active.removeAttribute('aria-busy')
    busy = false
  }
}

function showResult(title, details, secret = '') {
  byId('resultTitle').textContent = title
  byId('details').textContent = details
  byId('secret').textContent = secret
  byId('dismiss').textContent = secret ? '已保存密钥，关闭' : '关闭'
  result.showModal()
}

function operate(operation, item, trigger) {
  if (operation === 'resend' && !confirm(`确认重发订单 ${item.trade_no} 的支付通知？`)) return
  run(trigger, async () => {
    if (operation === 'probe') {
      const info = await request('/admin/probe', { id: item.id })
      showResult(`${item.name} · 探测结果`,
        `可用渠道　${info.channels?.join('、') || '无'}\n商品　${info.goods}\n单价　${yuan(info.price)}`)
      return
    }
    const response = await request(`/admin/${operation}`, { trade_no: item.trade_no })
    if (!response.ok) throw new Error('操作未确认，请刷新核实。')
    await refresh(operation === 'check' ? '查单完成' : '已提交重发请求')
  })
}

function edit(item) {
  editing = item
  form.reset()
  byId('formError').textContent = ''
  const merchant = view === 'merchants'
  byId('merchant').disabled = byId('merchant').hidden = !merchant
  byId('shop').disabled = byId('shop').hidden = merchant
  byId('rotateLabel').hidden = !item
  fields.token.required = !item
  fields.token.placeholder = item ? '留空保留，修改地址需重新填写' : '输入店铺令牌'
  byId('title').textContent = `${item ? '编辑' : '新增'}${views[view].name}`
  if (item) {
    fields.name.value = item.name
    fields.enabled.checked = item.enabled
    if (merchant) {
      fields.domains.value = item.domains?.join('\n') ?? ''
      for (const box of fields.methods) box.checked = item.methods?.includes(box.value)
    } else {
      for (const key of ['base', 'goods', 'channel', 'priority', 'rate', 'minimum', 'single', 'daily']) {
        fields[key].value = item[key]
      }
    }
  }
  editor.showModal()
}

form.onsubmit = event => {
  event.preventDefault()
  const data = new FormData(form)
  const payload = { name: fields.name.value.trim(), enabled: fields.enabled.checked }
  const merchant = view === 'merchants'
  if (merchant) {
    payload.pid = editing?.pid ?? ''
    payload.domains = fields.domains.value.split(/[\s,，]+/).filter(Boolean)
    payload.methods = data.getAll('methods')
    if (!payload.methods.length) {
      byId('formError').textContent = '请选择至少一种支付方式。'
      return
    }
    if (editing && fields.rotate.checked) {
      if (!confirm('原密钥将失效，确认重置？')) return
      payload.rotate = true
    }
  } else {
    payload.id = editing?.id ?? ''
    payload.priority = fields.priority.valueAsNumber
    for (const key of ['base', 'token', 'goods', 'channel', 'rate', 'minimum', 'single', 'daily']) {
      payload[key] = data.get(key).trim()
    }
  }
  run(event.submitter, async () => {
    const saved = await request(merchant ? '/admin/merchant' : '/admin/shop', payload)
    editor.close()
    if (merchant && saved.key) showResult('商户密钥', `PID　${saved.pid}\n密钥仅显示一次，请立即复制并妥善保存。`, saved.key)
    await refresh('已保存')
  })
}

function enterWorkspace() {
  byId('login').hidden = true
  byId('dashboard').hidden = false
  switchView('orders')
}

async function restoreSession() {
  try {
    await refresh()
    enterWorkspace()
  } catch (error) {
    byId('login').hidden = false
    if (error.status !== 401) byId('loginError').textContent = error.message
  }
}

byId('access').onsubmit = event => {
  event.preventDefault()
  run(event.submitter, async () => {
    const input = byId('adminToken')
    const login = request('/admin/login', { token: input.value.trim() })
    input.value = ''
    await login
    await refresh()
    enterWorkspace()
  })
}
for (const [key, label] of states) byId('filter').add(new Option(label, key))
for (const button of document.querySelectorAll('[data-view]')) button.onclick = () => switchView(button.dataset.view)
byId('filter').onchange = byId('search').oninput = render
byId('refresh').onclick = event => {
  const button = event.currentTarget
  if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
    const icon = button.querySelector('svg')
    icon.getAnimations().forEach(animation => animation.cancel())
    icon.animate([{ rotate: '0deg' }, { rotate: '360deg' }], { duration: 460, easing: 'ease-out' })
  }
  run(button, () => refresh())
}
byId('logout').onclick = event => run(event.currentTarget, async () => {
  await request('/admin/logout', {})
  location.replace('/admin')
})
byId('add').onclick = () => edit()
byId('cancel').onclick = () => editor.close()
editor.oncancel = event => { if (busy) event.preventDefault() }
editor.onclose = () => { fields.token.value = '' }
result.onclose = () => { byId('secret').textContent = '' }
byId('dismiss').onclick = () => result.close()

window.addEventListener('pageshow', event => {
  if (event.persisted) location.reload()
})
restoreSession()
