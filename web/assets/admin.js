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
const billing = byId('billing')
const inputs = billing.elements
let targetUser
inputs.plan.onchange = () => {
  inputs.days.disabled = inputs.days.parentElement.hidden = inputs.plan.value === 'free'
}
function openBilling(user) {
  targetUser = user
  billing.reset()
  if (user) inputs.plan.value = user.plan
  inputs.plan.onchange()
  for (const input of [inputs.count, inputs.valid_days]) input.disabled = input.parentElement.hidden = !!user
  byId('billingTitle').textContent = user ? user.email + ' · 立即替换套餐，有效期从现在重新计算' : '一次性激活码 · 同套餐续期，切换付费套餐时重新计时'
  byId('billingSubmit').textContent = user ? '确认替换' : '生成激活码'
  billing.hidden = false
  inputs.plan.focus()
}
byId('billingCancel').onclick = () => { billing.hidden = true }
async function updateUser(body) {
  await request('/admin/account', body)
  billing.hidden = true
  await refresh('账号已更新')
}
billing.onsubmit = event => {
  event.preventDefault()
  run(event.submitter, async () => {
    const plan = inputs.plan.value
    const days = plan === 'free' ? 0 : inputs.days.valueAsNumber
    if (targetUser) return updateUser({ id: targetUser.id, plan, days })
    const data = await request('/admin/code', { plan, days, count: inputs.count.valueAsNumber, valid_days: inputs.valid_days.valueAsNumber })
    billing.hidden = true
    showResult('请立即复制，关闭后无法查看', plan + ' · 激活截止 ' + new Date(data.valid_until * 1000).toLocaleString(), data.codes.join('\n'))
    byId('dismiss').textContent = '已保存激活码，关闭'
  })
}
const views = {
  users: {
    name: '激活码', placeholder: '搜索邮箱、账号 ID 或套餐',
    headings: ['邮箱 / ID', '套餐 / 到期时间', '本月用量 / 配额', '状态', '操作'],
    cells: user => [
      pair(user.email, user.id), pair(user.plan, user.expires ? new Date(user.expires * 1000).toLocaleString() : '长期'),
      user.used + ' / ' + user.quota, enabled({ enabled: !user.disabled }),
      group(action('调整套餐', () => openBilling(user)), action(user.disabled ? '启用' : '停用', event => {
        if (confirm((user.disabled ? '启用 ' : '停用并注销所有会话 ') + user.email + '？'))
          run(event.currentTarget, () => updateUser({ id: user.id, disabled: !user.disabled }))
      }))
    ]
  },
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
      pair(shopChannels(item).map(id => channelLabels[id] ?? id).join(' / '), `优先级 ${item.priority}`),
      shopFeeSummary(item), pair(yuan(item.single), yuan(item.daily)),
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
  billing.hidden = true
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
    if (view === 'users') state.users = (await request('/admin/cloud')).users
    else state = await request('/admin/state')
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

const channelLabels = { '1': '支付宝 · 1', '4': '微信 Native · 4', '5': '微信 JSPay · 5' }
const channelOrder = ['1', '4', '5']
function shopChannels(item) {
  const raw = Array.isArray(item?.channels) && item.channels.length ? item.channels : item?.channel ? [item.channel] : []
  const set = new Set(raw)
  return channelOrder.filter(id => set.has(id))
}
function shopChannelFee(item, id) {
  if (item?.fees?.[id]) return item.fees[id]
  if (item?.channel === id) return { rate: item.rate ?? '', minimum: item.minimum ?? '' }
  return null
}
function shopFeeSummary(item) {
  const list = shopChannels(item).map(id => [id, shopChannelFee(item, id)]).filter(([, fee]) => fee)
  const unique = new Set(list.map(([, fee]) => `${fee.rate}|${fee.minimum}`))
  if (unique.size <= 1) return pair(`${item.rate}%`, yuan(item.minimum))
  return pair(list.map(([id, fee]) => `${id}:${fee.rate}%`).join(' / '), list.map(([id, fee]) => `${id}:${yuan(fee.minimum)}`).join(' / '))
}
function selectedChannels() {
  return [...form.querySelectorAll('input[name="channels"]:checked')].map(box => box.value)
}

function updatePlatformFee() {
  const base = fields.base.value.trim().replace(/\/+$/, '')
  let cat = false
  try { cat = /(^|\.)catfk\.com\.?$/i.test(new URL(base).hostname) } catch {}
  fields.principal_limit.parentElement.hidden = !cat
  if (!cat) fields.principal_limit.value = ''
  const picked = selectedChannels()
  const primary = picked[0] ?? ''
  const presets = state?.fee_defaults?.[base]
  const allManaged = picked.length > 0 && picked.every(id => !!presets?.[id])
  const fee = presets?.[primary]
  const old = editing && editing.base === base ? shopChannelFee(editing, primary) : null
  for (const key of ['rate', 'minimum']) {
    fields[key].readOnly = allManaged
    if (allManaged && fee) fields[key].value = old ? old[key] : fee[key]
  }
}
fields.base.addEventListener('input', updatePlatformFee)
for (const box of form.querySelectorAll('input[name="channels"]')) box.addEventListener('change', updatePlatformFee)

function edit(item) {
  editing = item
  form.reset()
  byId('formError').textContent = ''
  const merchant = view === 'merchants'
  byId('merchant').disabled = byId('merchant').hidden = !merchant
  byId('shop').disabled = byId('shop').hidden = merchant
  byId('rotateLabel').hidden = !item
  fields.token.required = false
  fields.token.placeholder = item ? '留空保留，修改地址需重新填写' : '数字发和 CatFK 可留空，按已知渠道询价'
  byId('title').textContent = `${item ? '编辑' : '新增'}${views[view].name}`
  if (item) {
    fields.name.value = item.name
    fields.enabled.checked = item.enabled
    if (merchant) {
      fields.domains.value = item.domains?.join('\n') ?? ''
      for (const box of fields.methods) box.checked = item.methods?.includes(box.value)
    } else {
      for (const key of ['base', 'goods', 'priority', 'rate', 'minimum', 'single', 'daily', 'principal_limit']) {
        fields[key].value = item[key] ?? ''
      }
      const active = shopChannels(item)
      for (const box of form.querySelectorAll('input[name="channels"]')) box.checked = active.includes(box.value)
    }
  }
  if (!merchant) updatePlatformFee()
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
    const channels = channelOrder.filter(id => data.getAll('channels').includes(id))
    if (!channels.length) {
      byId('formError').textContent = '请至少选择一个支付渠道。'
      return
    }
    const base = data.get('base').trim().replace(/\/+$/, '')
    const presets = state?.fee_defaults?.[base]
    const rate = data.get('rate').trim()
    const minimum = data.get('minimum').trim()
    const fees = {}
    const feeUnchanged = editing && editing.base === base && rate === String(editing.rate ?? '') && minimum === String(editing.minimum ?? '')
    for (const id of channels) {
      const old = editing && editing.base === base ? shopChannelFee(editing, id) : null
      if (presets?.[id]) {
        if (old) fees[id] = { rate: old.rate, minimum: old.minimum }
      } else if (old && feeUnchanged) {
        fees[id] = { rate: old.rate, minimum: old.minimum }
      } else {
        fees[id] = { rate, minimum }
      }
    }
    payload.id = editing?.id ?? ''
    payload.priority = fields.priority.valueAsNumber
    payload.channel = channels[0]
    payload.channels = channels
    payload.fees = fees
    for (const key of ['base', 'token', 'goods', 'single', 'daily', 'principal_limit']) {
      payload[key] = data.get(key).trim()
    }
    payload.rate = fees[channels[0]]?.rate ?? rate
    payload.minimum = fees[channels[0]]?.minimum ?? minimum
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
for (const button of document.querySelectorAll('[data-view]')) button.onclick = () => {
  switchView(button.dataset.view)
  if (view === 'users') run(button, () => refresh())
}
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
byId('add').onclick = () => view === 'users' ? openBilling() : edit()
byId('cancel').onclick = () => editor.close()
editor.oncancel = event => { if (busy) event.preventDefault() }
editor.onclose = () => { fields.token.value = '' }
result.onclose = () => { byId('secret').textContent = '' }
byId('dismiss').onclick = () => result.close()

window.addEventListener('pageshow', event => {
  if (event.persisted) location.reload()
})
restoreSession()
