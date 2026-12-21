<script setup>
import { ref, computed, onMounted, onUnmounted, nextTick } from 'vue'
import * as api from '../wailsjs/go/main/App.js'
import { EventsOn, WindowSetLightTheme, WindowSetDarkTheme, WindowSetBackgroundColour, BrowserOpenURL, ClipboardSetText } from '../wailsjs/runtime/runtime.js'
import appIcon from './assets/appicon.svg'

// ---------- 状态 ----------
const state = ref(null)
const logs = ref([])
const testProgress = ref(null) // 批量测速进度
const tabs = [
  { key: 'nodes', label: '节点', icon: 'ri-server-line' },
  { key: 'conns', label: '连接', icon: 'ri-link' },
  { key: 'sub', label: '订阅 / 导入', icon: 'ri-rss-line' },
  { key: 'rules', label: '规则', icon: 'ri-route-line' },
  { key: 'settings', label: '设置', icon: 'ri-settings-3-line' },
  { key: 'logs', label: '日志', icon: 'ri-file-list-3-line' },
  { key: 'about', label: '关于', icon: 'ri-information-line' },
]
const tab = ref('nodes')
const toast = ref(null)
const busy = ref(false)
const sortBy = ref('default')
const hideInvalid = ref(false)
const updateState = ref(null)

let toastTimer = null
function notify(msg, type = 'info') {
  toast.value = { msg, type }
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { toast.value = null }, 3200)
}

// ---------- 主题 ----------
const theme = ref('light')
let appliedNativeTheme = ''
function normalizeTheme(v) {
  return v === 'dark' ? 'dark' : 'light'
}
function applyTheme(v) {
  const t = normalizeTheme(v)
  theme.value = t
  document.documentElement.setAttribute('data-theme', t)
  if (appliedNativeTheme === t) return
  appliedNativeTheme = t
  try {
    if (t === 'dark') {
      WindowSetDarkTheme()
      WindowSetBackgroundColour(20, 22, 28, 255)
    } else {
      WindowSetLightTheme()
      WindowSetBackgroundColour(244, 246, 250, 255)
    }
  } catch (_) {}
}
async function setTheme(v) {
  const next = normalizeTheme(v)
  if (next === theme.value) return
  applyTheme(next)
  if (settingsForm.value) settingsForm.value.theme = next
  try {
    await api.SetTheme(next)
  } catch (e) {
    notify(String(e), 'error')
  }
  await refresh()
}

async function refresh() {
  try {
    state.value = await api.GetState()
    sortBy.value = state.value.settings?.sort_by || 'default'
    hideInvalid.value = !!state.value.settings?.hide_invalid
    if (state.value.test?.running) testProgress.value = state.value.test
    applyTheme(state.value.settings?.theme)
  } catch (e) {
    notify('读取状态失败: ' + e, 'error')
  }
}

const running = computed(() => state.value?.status?.running)
const profiles = computed(() => state.value?.profiles || [])
const settings = computed(() => state.value?.settings || {})
const status = computed(() => state.value?.status || {})
const selectedId = computed(() => state.value?.status?.selected || '')
const totalCount = computed(() => state.value?.total ?? profiles.value.length)
const testing = computed(() => !!testProgress.value?.running)
const autoSwitchOn = computed(() => !!settings.value.auto_switch_best)
// 进度条：单独延迟/测速按 Done/Total 折算；组合模式延迟阶段 0~60%、下行阶段 60~100%
const testProgressWidth = computed(() => {
  const p = testProgress.value
  if (!p || !p.total) return 0
  if (p.mode === 'delay' || p.mode === 'speed') {
    return Math.min(p.done / p.total, 1) * 100
  }
  const delayPart = Math.min(p.done / p.total, 1) * 60
  const okCount = p.ok || 0
  const speedPart = okCount ? Math.min((p.speed_done || 0) / okCount, 1) * 40 : 0
  return Math.min(delayPart + speedPart, 100)
})

// 节点视图中的测速结果（id -> TestResult）
const resultMap = computed(() => {
  const m = {}
  for (const vp of profiles.value) {
    if (vp.result && vp.result.tested_at) m[vp.id] = vp.result
  }
  return m
})

// ---------- 生命周期 ----------
let logOff = null
let stateOff = null
let testOff = null
let delayOff = null
let updateOff = null
// 后台实时延迟刷新：后端只测延迟（几乎不耗流量），完成后推送全部节点的延迟结果
function applyDelayResults(results) {
  if (!state.value || !results) return
  let changed = false
  for (const vp of state.value.profiles || []) {
    const r = results[vp.id]
    if (r) { vp.result = r; changed = true }
  }
  // 排序 / 隐藏失效依赖后端重建视图
  if (changed && (hideInvalid.value || sortBy.value !== 'default')) refresh()
}
onMounted(async () => {
  await refresh()
  try {
    logs.value = await api.GetLogs()
  } catch (_) {}
  logOff = EventsOn('log', (entry) => {
    logs.value.push(entry)
    if (logs.value.length > 600) logs.value.splice(0, logs.value.length - 600)
    if (tab.value === 'logs') scrollLogs()
  })
  stateOff = EventsOn('state', (st) => {
    if (state.value) state.value.status = st
  })
  testOff = EventsOn('test-progress', (p) => {
    testProgress.value = p
  })
  delayOff = EventsOn('delay-update', applyDelayResults)
  updateOff = EventsOn('update-state', applyUpdateState)
  try {
    const us = await api.GetUpdateState()
    if (us) updateState.value = us
  } catch (_) {}
})
onUnmounted(() => {
  if (logOff) logOff()
  if (stateOff) stateOff()
  if (testOff) testOff()
  if (delayOff) delayOff()
  if (updateOff) updateOff()
  if (connTimer) { clearInterval(connTimer); connTimer = null }
})

// ---------- 代理开关 ----------
async function toggleProxy() {
  busy.value = true
  try {
    if (running.value) {
      await api.StopProxy()
      notify('代理已停止')
    } else {
      await api.StartProxy()
      notify('代理已启动')
    }
  } catch (e) {
    notify(String(e), 'error')
  } finally {
    busy.value = false
    await refresh()
  }
}

async function toggleGitProxy(enabled) {
  const next = enabled === undefined ? !settings.value.git_proxy : !!enabled
  try {
    await api.SetGitProxy(next)
    notify(next ? 'Git 代理已开启' : 'Git 代理已关闭')
  } catch (e) {
    notify(String(e), 'error')
  }
  if (settingsForm.value) settingsForm.value.git_proxy = next
  await refresh()
}

// ---------- 节点 ----------
async function selectNode(p) {
  try {
    await api.SelectProfile(p.id)
    notify('已切换到: ' + p.name)
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  }
}

async function testOne(p) {
  if (!running.value) return notify('请先启动代理', 'warn')
  try {
    await api.TestDelay(p.id)
  } catch (e) {}
  // 再测下行速度（不阻塞界面，失败不影响延迟结果）
  try {
    await api.TestSpeed(p.id)
  } catch (e) {}
  await refresh()
}

async function testSpeedOne(p) {
  if (!running.value) return notify('请先启动代理', 'warn')
  try {
    await api.TestSpeed(p.id)
    notify(`测速完成: ${p.name}`)
  } catch (e) {
    notify(String(e), 'error')
  }
  await refresh()
}

async function testAllDelays() {
  if (!running.value) return notify('请先启动代理', 'warn')
  if (testing.value) return
  testProgress.value = { total: totalCount.value, done: 0, ok: 0, failed: 0, speed_done: 0, speed_ok: 0, mode: 'delay', running: true, results: [] }
  try {
    await api.TestAllDelays()
    notify('延迟测速完成')
  } catch (e) {
    notify(String(e), 'error')
  } finally {
    await refresh()
  }
}
async function testAllSpeeds() {
  if (!running.value) return notify('请先启动代理', 'warn')
  if (testing.value) return
  testProgress.value = { total: 0, done: 0, ok: 0, failed: 0, speed_done: 0, speed_ok: 0, mode: 'speed', running: true, results: [] }
  try {
    await api.TestAllSpeeds()
    notify('下行测速完成')
  } catch (e) {
    notify(String(e), 'error')
  } finally {
    await refresh()
  }
}

async function cancelTest() {
  try { await api.CancelTest() } catch (_) {}
}

async function removeNode(p) {
  if (!confirm(`确定删除节点「${p.name}」？`)) return
  try {
    await api.RemoveProfile(p.id)
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  }
}

async function changeSort(e) {
  sortBy.value = e.target.value
  try { await api.SetSortBy(sortBy.value) } catch (_) {}
  await refresh()
}

async function toggleHideInvalid() {
  hideInvalid.value = !hideInvalid.value
  try { await api.SetHideInvalid(hideInvalid.value) } catch (_) {}
  await refresh()
}

async function toggleAutoSwitch() {
  const next = !autoSwitchOn.value
  try {
    await api.SetAutoSwitchBest(next)
    notify(next ? '已开启自动切换最佳节点（每 10 分钟巡检）' : '已关闭自动切换最佳节点')
  } catch (e) {
    notify(String(e), 'error')
  }
  await refresh()
}

function delayText(vp) {
  const r = resultMap.value[vp.id]
  if (!r || !r.tested_at) return ''
  if (!r.ok) return '失效'
  return r.delay_ms + ' ms'
}
function delayClass(vp) {
  const r = resultMap.value[vp.id]
  if (!r || !r.tested_at) return ''
  if (!r.ok) return 'bad'
  if (r.delay_ms < 150) return 'good'
  if (r.delay_ms < 400) return 'mid'
  return 'slow'
}
function speedText(vp) {
  const r = resultMap.value[vp.id]
  if (!r || !r.tested_at || !r.ok || !r.speed_bps) return ''
  return fmtSpeed(r.speed_bps)
}
function speedClass(vp) {
  const r = resultMap.value[vp.id]
  if (!r || !r.tested_at || !r.ok || !r.speed_bps) return ''
  if (r.speed_bps >= 5 * 1024 * 1024) return 'good'
  if (r.speed_bps >= 1 * 1024 * 1024) return 'mid'
  return 'slow'
}
function fmtSpeed(bps) {
  const n = Number(bps) || 0
  if (n < 1024) return n + ' B/s'
  const units = ['KB/s', 'MB/s', 'GB/s']
  let v = n / 1024, i = 0
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
  return v.toFixed(1) + ' ' + units[i]
}

// ---------- 添加节点表单 ----------
const showEditor = ref(false)
const editing = ref(null)
const emptyForm = () => ({
  id: '', name: '', type: 'vless', server: '', port: 443,
  uuid: '', password: '', method: 'aes-256-gcm', flow: '', alter_id: 0,
  security: 'auto', tls: true, sni: '', alpn: '', insecure: false,
  fingerprint: '', public_key: '', short_id: '',
  network: 'tcp', path: '', host: '', service_name: '',
  obfs_type: '', obfs_pass: '', congestion: '', udp_relay: '', multiplex: false,
})
const form = ref(emptyForm())

function openAdd() {
  editing.value = null
  form.value = emptyForm()
  showEditor.value = true
}
function openEdit(p) {
  editing.value = p
  form.value = { ...emptyForm(), ...p }
  showEditor.value = true
}
async function saveProfile() {
  const f = form.value
  if (!f.name || !f.server || !f.port) return notify('名称、服务器、端口为必填项', 'warn')
  f.port = Number(f.port) || 0
  try {
    await api.AddProfile({ ...f })
    showEditor.value = false
    notify(editing.value ? '节点已更新' : '节点已添加')
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  }
}

const typeNeeds = computed(() => {
  const t = form.value.type
  return {
    uuid: ['vless', 'vmess', 'tuic'].includes(t),
    password: ['trojan', 'shadowsocks', 'hysteria2', 'tuic', 'anytls'].includes(t),
    method: t === 'shadowsocks',
    flow: t === 'vless',
    alterId: t === 'vmess',
    security: t === 'vmess',
    tls: ['vless', 'vmess', 'trojan', 'hysteria2', 'tuic', 'anytls'].includes(t),
    transport: ['vless', 'vmess', 'trojan'].includes(t),
    obfs: t === 'hysteria2',
    tuic: t === 'tuic',
    multiplex: ['vless', 'vmess', 'trojan'].includes(t),
  }
})

// ---------- 链接导入 ----------
const linkText = ref('')
async function importLinks() {
  if (!linkText.value.trim()) return
  try {
    const n = await api.ImportLink(linkText.value)
    notify(`已导入 ${n} 个节点`)
    linkText.value = ''
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  }
}

// ---------- 订阅 ----------
const subUrl = ref('')
const subName = ref('')
async function importSub() {
  if (!subUrl.value.trim()) return notify('请填写订阅地址', 'warn')
  busy.value = true
  try {
    const n = await api.ImportFromURL(subUrl.value.trim(), subName.value.trim())
    notify(`订阅导入完成，新增 ${n} 个节点`)
    subUrl.value = ''
    subName.value = ''
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  } finally {
    busy.value = false
  }
}
const sources = computed(() => {
  const m = new Map()
  for (const p of profiles.value) {
    if (p.source && p.source !== 'manual') {
      m.set(p.source, (m.get(p.source) || 0) + 1)
    }
  }
  return [...m].map(([source, count]) => ({ source, count, name: source.replace(/^sub:/, '') }))
})
const editingSource = ref('')
const editingSourceName = ref('')
function startRenameSource(s) {
  editingSource.value = s.source
  editingSourceName.value = s.name
  nextTick(() => {
    const el = document.querySelector('.source-rename-input')
    if (el) { el.focus(); el.select() }
  })
}
async function commitRenameSource(s) {
  if (editingSource.value !== s.source) return
  const name = editingSourceName.value.trim()
  editingSource.value = ''
  if (!name || name === s.name) return
  try {
    await api.RenameSource(s.source, name)
    notify('订阅已重命名')
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  }
}
async function removeSource(s) {
  if (!confirm(`确定删除订阅「${s.name}」下的 ${s.count} 个节点？`)) return
  try {
    await api.RemoveSource(s.source)
    notify('订阅已移除')
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  }
}

// ---------- 设置 ----------
const settingsForm = ref(null)
async function saveSettings() {
  const s = { ...settingsForm.value }
  // 直连域名已在「规则」页单独维护，保存设置时沿用当前值，避免覆盖
  s.direct_domains = settings.value.direct_domains || []
  // 主题与 Git 代理为即时生效项，保存时以当前实际状态为准
  s.theme = theme.value
  s.git_proxy = !!settings.value.git_proxy
  try {
    await api.UpdateSettings(s)
    notify('设置已保存')
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  }
}
function syncSettingsForm() {
  settingsForm.value = { ...settings.value }
}
// ---------- 规则 ----------
const rulesDirectText = ref('')
const rulesSaving = ref(false)
function syncRulesForm() {
  rulesDirectText.value = (settings.value.direct_domains || []).join('\n')
}
const routeModes = [
  { key: 'rule', label: '规则', desc: '规则模式：国内站点与私有地址直连，国外站点走当前节点' },
  { key: 'global', label: '全局', desc: '全局模式：除私有地址外全部流量走当前节点' },
  { key: 'direct', label: '直连', desc: '直连模式：全部流量直连，不使用节点' },
]
async function setMode(mode) {
  if (status.value.mode === mode) return
  try {
    await api.SetMode(mode)
    notify('已切换到' + ({ rule: '规则模式', global: '全局模式', direct: '直连模式' }[mode] || mode))
  } catch (err) {
    notify(String(err), 'error')
  }
  await refresh()
}
async function saveDirectDomains() {
  const domains = rulesDirectText.value.split(/\s+/).map(x => x.trim()).filter(Boolean)
  rulesSaving.value = true
  try {
    await api.UpdateDirectDomains(domains)
    notify('规则已保存')
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  } finally {
    rulesSaving.value = false
  }
  syncRulesForm()
}
async function resetDirectDomains() {
  rulesSaving.value = true
  try {
    await api.ResetDirectDomains()
    notify('已恢复默认直连域名')
    await refresh()
  } catch (e) {
    notify(String(e), 'error')
  } finally {
    rulesSaving.value = false
  }
  syncRulesForm()
}
async function toggleSmartRoute(enabled) {
  rulesSaving.value = true
  try {
    await api.SetSmartRoute(enabled)
    notify(enabled ? '已开启智能分流' : '已关闭智能分流')
  } catch (e) {
    notify(String(e), 'error')
  } finally {
    rulesSaving.value = false
  }
  await refresh()
  syncRulesForm()
}
function switchTab(key) {
  tab.value = key
  if (key === 'settings') syncSettingsForm()
  if (key === 'rules') syncRulesForm()
  if (key === 'conns') openConnections()
  else stopConnTimer()
}
onMounted(async () => {
  await refresh()
  syncSettingsForm()
  syncRulesForm()
})

// ---------- 关于 ----------
const about = computed(() => {
  const v = state.value?.version || '-'
  return {
    name: 'cuntrubo',
    version: v,
    core: state.value?.core_version || '-',
    dataDir: state.value?.data_dir || '-',
    desc: '基于 sing-box 引擎的代理客户端。',
  }
})
function copyText(text) {
  if (!text || text === '-') return
  ClipboardSetText(text)
    .then(() => notify('已复制'))
    .catch(() => notify('复制失败', 'error'))
}
function openURL(url) {
  BrowserOpenURL(url)
}

// ---------- 检查更新 / 自动更新 ----------
let updateNotifiedVersion = ''
function applyUpdateState(s) {
  if (!s) return
  const prev = updateState.value
  updateState.value = s
  // 自动检查（或手动检查）发现新版本时提示一次
  if (s.has_update && !s.checking && !s.error && (!prev || !prev.has_update)) {
    if (updateNotifiedVersion !== s.latest_version) {
      updateNotifiedVersion = s.latest_version
      notify('发现新版本 v' + s.latest_version + '，可在「关于」页查看更新')
    }
  }
}
async function checkUpdate(manual = true) {
  try {
    const s = await api.CheckUpdate()
    applyUpdateState(s)
    if (manual && s && !s.has_update && !s.error) notify('当前已是最新版本')
  } catch (e) {
    if (manual) notify('检查更新失败: ' + e, 'error')
    try {
      const us = await api.GetUpdateState()
      if (us) updateState.value = us
    } catch (_) {}
  }
}
async function downloadUpdate() {
  if (!updateState.value?.has_update) return
  try {
    await api.DownloadUpdate()
    notify('更新包已下载并通过 SHA-256 校验')
  } catch (e) {
    notify('下载更新失败: ' + e, 'error')
    try {
      const us = await api.GetUpdateState()
      if (us) updateState.value = us
    } catch (_) {}
  }
}
async function installUpdate() {
  if (!updateState.value?.downloaded) return
  if (!window.confirm('将退出当前程序，替换为新版本后自动重启。代理会在重启后恢复运行，是否继续？')) return
  try {
    await api.InstallUpdate()
    notify('正在重启并安装更新…')
  } catch (e) {
    notify('安装更新失败: ' + e, 'error')
  }
}

// ---------- 日志 ----------
const logBox = ref(null)
const logLevel = ref('all')
const logKeywords = ref('')
const filteredLogs = computed(() => {
  let arr = logs.value
  if (logLevel.value !== 'all') {
    arr = arr.filter(l => l.level === logLevel.value)
  }
  const kw = logKeywords.value.trim().toLowerCase()
  if (kw) {
    arr = arr.filter(l => l.msg.toLowerCase().includes(kw))
  }
  return arr
})
async function scrollLogs() {
  await nextTick()
  if (logBox.value) logBox.value.scrollTop = logBox.value.scrollHeight
}
async function clearLogs() {
  await api.ClearLogs()
  await refreshLogs()
}
async function refreshLogs() {
  try { logs.value = await api.GetLogs() } catch (_) {}
}

async function openConfigFile() {
  try {
    await api.OpenConfigFile()
  } catch (e) {
    notify('打开配置文件失败: ' + e, 'error')
  }
}

// ---------- 连接详情 ----------
const connTab = ref('active') // active / closed
const connSnapshot = ref({ active: [], closed: [] })
const connLoading = ref(false)
const connExpanded = ref({}) // id -> true
let connTimer = null

const connList = computed(() => connSnapshot.value?.[connTab.value] || [])
const connCount = computed(() => connSnapshot.value?.active?.length || 0)

async function refreshConnections() {
  try {
    connSnapshot.value = await api.GetConnections()
  } catch (e) {
    // 代理暂停时静默
    if (!running.value) connSnapshot.value = { active: [], closed: [] }
  }
}
async function openConnections() {
  connTab.value = 'active'
  connExpanded.value = {}
  connLoading.value = true
  await refreshConnections()
  connLoading.value = false
  if (!connTimer) {
    connTimer = setInterval(() => {
      if (tab.value === 'conns') refreshConnections()
    }, 1000)
  }
}
function stopConnTimer() {
  if (connTimer) {
    clearInterval(connTimer)
    connTimer = null
  }
}
function toggleConnExpand(id) {
  const next = { ...connExpanded.value }
  if (next[id]) delete next[id]
  else next[id] = true
  connExpanded.value = next
}
async function disconnectOne(c) {
  try {
    await api.CloseConnection(c.id)
    notify('连接已断开')
    await refreshConnections()
  } catch (e) {
    notify(String(e), 'error')
  }
}
async function disconnectAll() {
  if (!connCount.value) return
  if (!confirm(`确定断开全部 ${connCount.value} 条活动连接？`)) return
  try {
    const n = await api.CloseAllConnections()
    notify(`已断开 ${n} 条连接`)
    await refreshConnections()
  } catch (e) {
    notify(String(e), 'error')
  }
}

function fmtDuration(ms) {
  ms = Math.max(0, Number(ms) || 0)
  if (ms < 1000) return ms + ' ms'
  const s = Math.floor(ms / 1000)
  if (s < 60) return s + ' s'
  const m = Math.floor(s / 60)
  if (m < 60) return m + ' 分 ' + (s % 60) + ' 秒'
  const h = Math.floor(m / 60)
  return h + ' 时 ' + (m % 60) + ' 分'
}
function fmtClock(ms) {
  if (!ms) return ''
  const d = new Date(ms)
  const p = (n) => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}
function fmtDateTime(ms) {
  if (!ms) return ''
  const d = new Date(ms)
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}
function netClass(net) {
  return net === 'udp' ? 'udp' : 'tcp'
}

// ---------- 工具 ----------
function fmtBytes(n) {
  n = Number(n) || 0
  if (n < 1024) return n + ' B'
  const units = ['KB', 'MB', 'GB', 'TB']
  let v = n / 1024, i = 0
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
  return v.toFixed(1) + ' ' + units[i]
}
function fmtRate(n) { return fmtBytes(n) + '/s' }
function kindLabel(t) {
  return ({ vless: 'VLESS', vmess: 'VMess', trojan: 'Trojan', shadowsocks: 'SS', hysteria2: 'HY2', tuic: 'TUIC', anytls: 'AnyTLS' })[t] || t
}
function kindColor(t) {
  return `var(--kind-${t}, var(--kind-default))`
}

// ---------- 节点分类 ----------
const REGION_ZH = {
  HK: '香港', TW: '台湾', MO: '澳门', CN: '中国', SG: '新加坡', JP: '日本', KR: '韩国',
  US: '美国', CA: '加拿大', GB: '英国', FR: '法国', DE: '德国', IT: '意大利', NO: '挪威',
  NL: '荷兰', BE: '比利时', CH: '瑞士', AT: '奥地利', SE: '瑞典', FI: '芬兰', DK: '丹麦',
  IE: '爱尔兰', ES: '西班牙', PT: '葡萄牙', PL: '波兰', CZ: '捷克', HU: '匈牙利',
  RO: '罗马尼亚', BG: '保加利亚', GR: '希腊', IS: '冰岛', LU: '卢森堡', EE: '爱沙尼亚',
  LV: '拉脱维亚', LT: '立陶宛', RS: '塞尔维亚', HR: '克罗地亚', SK: '斯洛伐克', SI: '斯洛文尼亚',
  CY: '塞浦路斯', MT: '马耳他', UA: '乌克兰', RU: '俄罗斯', TR: '土耳其', IL: '以色列',
  AE: '阿联酋', SA: '沙特', QA: '卡塔尔', KW: '科威特', BH: '巴林', OM: '阿曼', JO: '约旦',
  LB: '黎巴嫩', IQ: '伊拉克', IR: '伊朗', EG: '埃及', MA: '摩洛哥', TN: '突尼斯',
  DZ: '阿尔及利亚', NG: '尼日利亚', KE: '肯尼亚', GH: '加纳', ET: '埃塞俄比亚', TZ: '坦桑尼亚',
  ZA: '南非', MU: '毛里求斯', AU: '澳洲', NZ: '新西兰', PH: '菲律宾', TH: '泰国',
  VN: '越南', MY: '马来西亚', ID: '印度尼西亚', IN: '印度', PK: '巴基斯坦', BD: '孟加拉',
  LK: '斯里兰卡', NP: '尼泊尔', KH: '柬埔寨', MM: '缅甸', LA: '老挝', MN: '蒙古',
  KZ: '哈萨克斯坦', UZ: '乌兹别克斯坦', KG: '吉尔吉斯斯坦', GE: '格鲁吉亚', AM: '亚美尼亚',
  AZ: '阿塞拜疆', AR: '阿根廷', BR: '巴西', CL: '智利', MX: '墨西哥', PE: '秘鲁',
  CO: '哥伦比亚', VE: '委内瑞拉', UY: '乌拉圭', PA: '巴拿马', PR: '波多黎各', GU: '关岛',
}
const REGION_KEYWORDS = [
  ['香港', 'HK'], ['台湾', 'TW'], ['台灣', 'TW'], ['台北', 'TW'], ['台中', 'TW'], ['高雄', 'TW'],
  ['澳门', 'MO'], ['澳門', 'MO'], ['回国', 'CN'], ['中国', 'CN'], ['国内', 'CN'],
  ['新加坡', 'SG'], ['狮城', 'SG'], ['日本', 'JP'], ['东京', 'JP'], ['東京', 'JP'], ['大阪', 'JP'],
  ['韩国', 'KR'], ['韓國', 'KR'], ['首尔', 'KR'], ['首爾', 'KR'],
  ['美国', 'US'], ['美國', 'US'], ['洛杉矶', 'US'], ['圣何塞', 'US'], ['硅谷', 'US'], ['纽约', 'US'],
  ['西雅图', 'US'], ['达拉斯', 'US'], ['芝加哥', 'US'], ['凤凰城', 'US'], ['波特兰', 'US'],
  ['加拿大', 'CA'], ['多伦多', 'CA'], ['温哥华', 'CA'], ['英国', 'GB'], ['英國', 'GB'], ['伦敦', 'GB'],
  ['法国', 'FR'], ['法國', 'FR'], ['巴黎', 'FR'], ['德国', 'DE'], ['德國', 'DE'], ['法兰克福', 'DE'],
  ['意大利', 'IT'], ['米兰', 'IT'], ['挪威', 'NO'], ['荷兰', 'NL'], ['阿姆斯特丹', 'NL'],
  ['瑞士', 'CH'], ['瑞典', 'SE'], ['芬兰', 'FI'], ['丹麦', 'DK'], ['爱尔兰', 'IE'],
  ['西班牙', 'ES'], ['葡萄牙', 'PT'], ['波兰', 'PL'], ['捷克', 'CZ'], ['匈牙利', 'HU'],
  ['罗马尼亚', 'RO'], ['保加利亚', 'BG'], ['希腊', 'GR'], ['冰岛', 'IS'], ['卢森堡', 'LU'],
  ['爱沙尼亚', 'EE'], ['拉脱维亚', 'LV'], ['立陶宛', 'LT'], ['塞尔维亚', 'RS'], ['克罗地亚', 'HR'],
  ['乌克兰', 'UA'], ['俄罗斯', 'RU'], ['莫斯科', 'RU'], ['土耳其', 'TR'], ['伊斯坦布尔', 'TR'],
  ['阿联酋', 'AE'], ['迪拜', 'AE'], ['沙特', 'SA'], ['卡塔尔', 'QA'], ['以色列', 'IL'],
  ['尼日利亚', 'NG'], ['肯尼亚', 'KE'], ['南非', 'ZA'], ['埃及', 'EG'], ['摩洛哥', 'MA'],
  ['澳洲', 'AU'], ['澳大利亚', 'AU'], ['悉尼', 'AU'], ['墨尔本', 'AU'], ['新西兰', 'NZ'],
  ['菲律宾', 'PH'], ['马尼拉', 'PH'], ['泰国', 'TH'], ['曼谷', 'TH'], ['越南', 'VN'],
  ['马来西亚', 'MY'], ['吉隆坡', 'MY'], ['印度尼西亚', 'ID'], ['印尼', 'ID'], ['雅加达', 'ID'],
  ['印度', 'IN'], ['孟买', 'IN'], ['巴基斯坦', 'PK'], ['孟加拉', 'BD'], ['斯里兰卡', 'LK'],
  ['尼泊尔', 'NP'], ['柬埔寨', 'KH'], ['金边', 'KH'], ['缅甸', 'MM'], ['老挝', 'LA'], ['蒙古', 'MN'],
  ['哈萨克斯坦', 'KZ'], ['乌兹别克斯坦', 'UZ'], ['格鲁吉亚', 'GE'], ['亚美尼亚', 'AM'], ['阿塞拜疆', 'AZ'],
  ['阿根廷', 'AR'], ['巴西', 'BR'], ['圣保罗', 'BR'], ['智利', 'CL'], ['墨西哥', 'MX'], ['秘鲁', 'PE'],
  ['哥伦比亚', 'CO'], ['委内瑞拉', 'VE'], ['乌拉圭', 'UY'], ['巴拿马', 'PA'],
].sort((a, b) => b[0].length - a[0].length)
const INFO_RE = /剩余|流量|到期|过期|官网|网址|套餐|重置|客服|公告|频道|群组|订阅|telegram|t\.me/i

function flagClass(code) {
  if (!code || !/^[A-Z]{2}$/.test(code)) return ''
  return 'fi fi-' + code.toLowerCase()
}
function regionOf(p) {
  const name = p.name || ''
  if (INFO_RE.test(name)) return { key: 'info', label: '信息', code: '', order: 2 }
  const m = name.match(/[\u{1F1E6}-\u{1F1FF}]{2}/u)
  if (m) {
    const code = [...m[0]].map(c => String.fromCharCode(c.codePointAt(0) - 0x1F1E6 + 65)).join('')
    return { key: code, label: REGION_ZH[code] || code, code, order: 0 }
  }
  for (const [kw, code] of REGION_KEYWORDS) {
    if (name.includes(kw)) return { key: code, label: REGION_ZH[code] || code, code, order: 0 }
  }
  return { key: 'other', label: '其他', code: '', order: 1 }
}
function lineOf(p) {
  const n = (p.name || '').toUpperCase()
  if (n.includes('IEPL')) return 'IEPL'
  if (n.includes('IPLC')) return 'IPLC'
  if (/中转|中轉/.test(n)) return '中转'
  if (/直连|直連/.test(n)) return '直连'
  return ''
}
function providerOf(p) {
  if (!p.source || p.source === 'manual') return '手动添加'
  return p.source.replace(/^sub:/, '')
}
function shortName(p) {
  let n = (p.name || '').replace(/[\u{1F1E6}-\u{1F1FF}]{2}/gu, '')
  n = n.replace(/^[\s|｜\-–—:：·]+/, '')
  const r = regionOf(p)
  if (r.order === 0) {
    const idx = n.indexOf(r.label)
    if (idx >= 0 && idx <= 2) n = n.slice(idx + r.label.length)
  }
  n = n.replace(/^[\s|｜\-–—:：·]+/, '')
  return n || p.name
}
function cardShort(p) {
  const r = regionOf(p)
  const n = shortName(p)
  return r.code && n === r.label ? '' : n
}

const groupBy = ref(loadGroupBy())
const searchQuery = ref('')
const collapsedGroups = ref({})

function loadGroupBy() {
  try {
    const v = localStorage.getItem('cuntrubo.groupBy')
    if (['region', 'provider', 'protocol', 'line', 'none'].includes(v)) return v
  } catch (_) {}
  return 'region'
}
function setGroupBy(e) {
  groupBy.value = e.target.value
  collapsedGroups.value = {}
  try { localStorage.setItem('cuntrubo.groupBy', groupBy.value) } catch (_) {}
}
function resetFilters() {
  searchQuery.value = ''
}
function toggleGroup(key) {
  collapsedGroups.value = { ...collapsedGroups.value, [key]: !collapsedGroups.value[key] }
}
const allCollapsed = computed(() => groups.value.length > 0 && groups.value.every(g => collapsedGroups.value[g.key]))
function toggleCollapseAll() {
  if (allCollapsed.value) {
    collapsedGroups.value = {}
  } else {
    const m = {}
    for (const g of groups.value) m[g.key] = true
    collapsedGroups.value = m
  }
}

const visibleProfiles = computed(() => {
  let arr = profiles.value
  const q = searchQuery.value.trim().toLowerCase()
  if (q) {
    arr = arr.filter(p =>
      (p.name || '').toLowerCase().includes(q) ||
      (p.server || '').toLowerCase().includes(q) ||
      providerOf(p).toLowerCase().includes(q))
  }
  return arr
})

const groups = computed(() => {
  if (groupBy.value === 'none') return []
  const map = new Map()
  for (const p of visibleProfiles.value) {
    let key, label, code = '', order = 0
    if (groupBy.value === 'region') {
      const r = regionOf(p); key = r.key; label = r.label; code = r.code; order = r.order
    } else if (groupBy.value === 'protocol') {
      key = p.type; label = kindLabel(p.type)
    } else if (groupBy.value === 'provider') {
      key = providerOf(p); label = key
    } else {
      key = lineOf(p) || '其他'; label = key; order = key === '其他' ? 1 : 0
    }
    let g = map.get(key)
    if (!g) { g = { key, label, code, order, items: [] }; map.set(key, g) }
    g.items.push(p)
  }
  const arr = [...map.values()]
  arr.sort((a, b) => (a.order - b.order) || (b.items.length - a.items.length) || a.label.localeCompare(b.label))
  for (const g of arr) g.best = bestResult(g.items)
  return arr
})
function bestResult(items) {
  let best = null
  for (const p of items) {
    const r = resultMap.value[p.id]
    if (!r || !r.tested_at || !r.ok) continue
    if (!best || r.delay_ms < best.delay_ms) best = r
  }
  return best
}
function delayClassByMs(ms) {
  if (ms < 150) return 'good'
  if (ms < 400) return 'mid'
  return 'slow'
}
function isInvalid(p) {
  return !!(p.result && p.result.tested_at && !p.result.ok)
}
</script>

<template>
  <div v-if="!state" class="loading">加载中…</div>

  <div v-else class="layout">
    <div class="layout-body">
    <!-- 侧栏 -->
    <aside class="sidebar">
      <nav class="nav">
        <button v-for="t in tabs" :key="t.key" class="nav-item" :class="{ active: tab === t.key }" @click="switchTab(t.key)">
          <span class="nav-main">
            <i :class="t.icon" class="nav-ico"></i>
            <span class="nav-label">{{ t.label }}</span>
          </span>
          <span v-if="t.key === 'nodes'" class="badge">{{ profiles.length }}</span>
          <span v-else-if="t.key === 'conns' && running && status.traffic?.connections" class="badge">{{ status.traffic.connections }}</span>
        </button>
      </nav>
      <div class="sidebar-foot">
        <button v-if="running" class="side-proxy danger" :disabled="busy" @click="toggleProxy">停止代理</button>
        <button v-else class="side-proxy primary" :disabled="busy" @click="toggleProxy">启动代理</button>
      </div>
    </aside>

    <!-- 主区域 -->
    <main class="main">
        <!-- 节点页 -->
        <section v-if="tab === 'nodes'" class="panel">
          <div class="panel-head">
            <div class="panel-title">
              节点
              <span class="muted">{{ profiles.length }}<template v-if="hideInvalid || sortBy !== 'default'"> / {{ totalCount }}</template> 个</span>
            </div>
            <div class="row gap">
              <button class="small primary" @click="openAdd">+ 添加节点</button>
            </div>
          </div>

          <div class="toolbar">
            <div class="tool-group">
              <span class="tool-label">分组</span>
              <select class="tool-select" :value="groupBy" @change="setGroupBy" title="节点分组方式">
                <option value="region">地域</option>
                <option value="provider">提供商</option>
                <option value="protocol">协议</option>
                <option value="line">线路</option>
                <option value="none">不分组</option>
              </select>
            </div>
            <div class="tool-group">
              <span class="tool-label">排序</span>
              <select class="tool-select narrow" :value="sortBy" @change="changeSort" title="节点排序">
                <option value="default">默认顺序</option>
                <option value="speed">按速度（快→慢）</option>
                <option value="delay">按延迟（低→高）</option>
              </select>
            </div>
            <input v-model="searchQuery" class="search-input" placeholder="搜索节点 / 服务器 / 订阅…">
            <button class="small toggle" :class="{ on: hideInvalid }" @click="toggleHideInvalid" title="隐藏测速失败的节点">
              {{ hideInvalid ? '✓ ' : '' }}隐藏失效节点
            </button>
            <button class="small toggle" :class="{ on: autoSwitchOn }" @click="toggleAutoSwitch" title="定时测速并自动切换到最佳节点">
              {{ autoSwitchOn ? '✓ ' : '' }}自动切换最佳节点
            </button>
            <button v-if="groupBy !== 'none' && groups.length" class="small ghost" @click="toggleCollapseAll" :title="allCollapsed ? '展开全部分组' : '折叠全部分组'">
              {{ allCollapsed ? '全部展开' : '全部折叠' }}
            </button>
            <div class="tool-spacer"></div>
            <template v-if="testing">
              <span class="test-progress">
                <template v-if="testProgress.mode === 'delay'">
                  延迟测速 {{ testProgress.done }}/{{ testProgress.total }}
                  <span class="tp-ok">✓{{ testProgress.ok }}</span>
                  <span class="tp-fail">✗{{ testProgress.failed }}</span>
                </template>
                <template v-else-if="testProgress.mode === 'speed'">
                  下行测速 {{ testProgress.done }}/{{ testProgress.total }}
                  <span class="tp-ok">✓{{ testProgress.speed_ok }}</span>
                  <span class="tp-fail">✗{{ testProgress.failed }}</span>
                </template>
                <template v-else-if="testProgress.done < testProgress.total">
                  延迟测速 {{ testProgress.done }}/{{ testProgress.total }}
                  <span class="tp-ok">✓{{ testProgress.ok }}</span>
                  <span class="tp-fail">✗{{ testProgress.failed }}</span>
                </template>
                <template v-else>
                  下行测速 {{ testProgress.speed_done }}/{{ testProgress.ok }}
                  <span class="tp-ok">✓{{ testProgress.speed_ok }}</span>
                </template>
              </span>
              <button class="small ghost danger" @click="cancelTest">停止</button>
            </template>
            <template v-else>
              <button class="small" :disabled="!running || busy" @click="testAllDelays" title="仅测试全部节点的延迟，不下载测速数据">测延迟</button>
              <button class="small" :disabled="!running || busy" @click="testAllSpeeds" title="仅对已有可用延迟结果的节点测试下行速度">测速</button>
            </template>
            <div class="mode-seg" title="路由模式">
              <button v-for="m in routeModes" :key="m.key" :class="{ active: status.mode === m.key }" :title="m.desc" @click="setMode(m.key)">{{ m.label }}</button>
            </div>
          </div>

          <div class="nodes-body">
          <div class="nodes-main">
          <div v-if="testing" class="progress-bar">
            <div class="progress-fill" :style="{ width: testProgressWidth + '%' }"></div>
          </div>

          <div class="node-list">
            <div v-if="profiles.length === 0" class="empty">
              <div class="empty-ico">⇅</div>
              <div v-if="totalCount > 0 && hideInvalid">全部节点都被隐藏了（都已失效）</div>
              <div v-else>还没有节点</div>
              <div class="muted" v-if="totalCount === 0">在「订阅 / 导入」页粘贴分享链接或订阅地址，或点击「添加节点」手动填写</div>
              <button v-if="totalCount > 0" class="small" @click="toggleHideInvalid">显示全部节点</button>
            </div>

            <div v-else-if="visibleProfiles.length === 0" class="empty">
              <div class="empty-ico">⌕</div>
              <div>没有符合条件的节点</div>
              <button class="small" @click="resetFilters">清除筛选</button>
            </div>

            <!-- 分组视图：紧凑卡片网格 -->
            <template v-else-if="groupBy !== 'none'">
              <section v-for="g in groups" :key="g.key" class="group">
                <div class="group-head" @click="toggleGroup(g.key)">
                  <span class="group-chev" :class="{ open: !collapsedGroups[g.key] }">▸</span>
                  <span v-if="g.code" class="group-flag" :class="flagClass(g.code)"></span>
                  <i v-else-if="g.key === 'other'" class="ri-global-line group-flag"></i>
                  <i v-else-if="g.key === 'info'" class="ri-information-line group-flag"></i>
                  <span class="group-name">{{ g.label }}</span>
                  <span class="group-count">{{ g.items.length }}</span>
                  <span v-if="g.best" class="group-best" :class="delayClassByMs(g.best.delay_ms)">
                    最低 {{ g.best.delay_ms }} ms
                  </span>
                </div>
                <div v-if="!collapsedGroups[g.key]" class="group-grid">
                  <div v-for="vp in g.items" :key="vp.id" class="g-node"
                       :class="{ selected: vp.id === selectedId, invalid: isInvalid(vp) }"
                       :title="vp.name" @click="selectNode(vp)">
                    <span class="node-radio"><span v-if="vp.id === selectedId"></span></span>
                    <div class="g-main">
                      <div class="g-name">
                        <template v-if="regionOf(vp).code">
                          <span class="g-flag" :class="flagClass(regionOf(vp).code)"></span>
                          <span class="g-region">{{ regionOf(vp).label }}</span>
                        </template>
                        <span class="g-name-text">{{ cardShort(vp) }}</span>
                      </div>
                      <div class="g-meta">
                        <span class="g-kind" :style="{ color: kindColor(vp.type) }">{{ kindLabel(vp.type) }}</span>
                        <span v-if="groupBy !== 'line' && lineOf(vp)" class="meta-tag">{{ lineOf(vp) }}</span>
                        <span v-if="vp.public_key" class="meta-tag">Reality</span>
                        <span v-else-if="vp.tls" class="meta-tag">TLS</span>
                        <span v-if="vp.network && vp.network !== 'tcp'" class="meta-tag">{{ vp.network }}</span>
                      </div>
                    </div>
                    <div class="g-metrics">
                      <span class="delay-val" :class="delayClass(vp)">{{ delayText(vp) || '—' }}</span>
                      <span class="speed-val" :class="speedClass(vp)">{{ speedText(vp) || '—' }}</span>
                    </div>
                    <div class="g-actions" @click.stop>
                      <button class="small ghost icon-btn" :disabled="!running" @click="testOne(vp)" title="测延迟+速度"><i class="ri-speed-up-line"></i></button>
                      <button class="small ghost icon-btn" @click="openEdit(vp)" title="编辑"><i class="ri-edit-line"></i></button>
                      <button class="small ghost icon-btn danger" @click="removeNode(vp)" title="删除"><i class="ri-delete-bin-line"></i></button>
                    </div>
                  </div>
                </div>
              </section>
            </template>

            <!-- 平铺视图 -->
            <template v-else>
              <div v-for="(vp, idx) in visibleProfiles" :key="vp.id" class="node"
                   :class="{ selected: vp.id === selectedId, invalid: isInvalid(vp) }"
                   @click="selectNode(vp)">
                <div class="node-radio"><span v-if="vp.id === selectedId"></span></div>
                <div class="node-rank" v-if="sortBy !== 'default' || testing">{{ idx + 1 }}</div>
                <div class="kind-tag" :style="{ color: kindColor(vp.type), borderColor: kindColor(vp.type) }">{{ kindLabel(vp.type) }}</div>
                <div class="node-main">
                  <div class="node-name-line">
                    <span class="node-name">{{ vp.name }}</span>
                    <span class="delay-val" :class="delayClass(vp)" title="延迟">{{ delayText(vp) || '—' }}</span>
                    <span class="speed-val" :class="speedClass(vp)" title="下行速度">{{ speedText(vp) || '—' }}</span>
                  </div>
                  <div class="node-meta">
                    <span v-if="regionOf(vp).code" class="meta-tag region-tag" :title="regionOf(vp).label">
                      <span :class="flagClass(regionOf(vp).code)"></span>{{ regionOf(vp).label }}
                    </span>
                    {{ vp.server }}:{{ vp.port }}
                    <span v-if="vp.tls || vp.public_key" class="meta-tag">TLS</span>
                    <span v-if="vp.public_key" class="meta-tag">Reality</span>
                    <span v-if="vp.network && vp.network !== 'tcp'" class="meta-tag">{{ vp.network }}</span>
                    <span v-if="vp.source && vp.source !== 'manual'" class="meta-tag src">{{ vp.source.replace(/^sub:/, '') }}</span>
                  </div>
                </div>
                <div class="node-actions" @click.stop>
                  <button class="small ghost icon-btn" :disabled="!running" @click="testOne(vp)" title="测延迟+速度"><i class="ri-speed-up-line"></i></button>
                  <button class="small ghost icon-btn" @click="openEdit(vp)" title="编辑"><i class="ri-edit-line"></i></button>
                  <button class="small ghost icon-btn danger" @click="removeNode(vp)" title="删除"><i class="ri-delete-bin-line"></i></button>
                </div>
              </div>
            </template>
          </div>
          </div>
          </div>
        </section>

        <!-- 连接页 -->
        <section v-if="tab === 'conns'" class="panel">
          <div class="panel-head">
            <div class="panel-title">
              连接
              <span class="muted">{{ running ? '活动 ' + connCount + ' 条' : '代理未运行' }}</span>
            </div>
            <div class="row gap">
              <button v-if="connTab === 'active' && connCount" class="small ghost danger" @click="disconnectAll">断开全部</button>
            </div>
          </div>
          <div class="conn-tabs">
            <button class="conn-tab" :class="{ active: connTab === 'active' }" @click="connTab = 'active'">
              活动连接 <span class="conn-tab-badge">{{ connSnapshot?.active?.length || 0 }}</span>
            </button>
            <button class="conn-tab" :class="{ active: connTab === 'closed' }" @click="connTab = 'closed'">
              最近关闭 <span class="conn-tab-badge">{{ connSnapshot?.closed?.length || 0 }}</span>
            </button>
            <div class="tool-spacer"></div>
            <span class="muted">每秒自动刷新</span>
          </div>
          <div class="conn-body">
            <div v-if="connLoading" class="muted conn-empty">加载中…</div>
            <div v-else-if="!running && connList.length === 0" class="conn-empty muted">代理未运行，启动后可查看连接</div>
            <div v-else-if="connList.length === 0" class="conn-empty muted">
              {{ connTab === 'active' ? '当前没有活动连接' : '没有最近关闭的连接' }}
            </div>

            <div v-for="c in connList" :key="c.id" class="conn-row" :class="{ open: connExpanded[c.id] }">
              <div class="conn-summary" @click="toggleConnExpand(c.id)">
                <span class="conn-net" :class="netClass(c.network)">{{ (c.network || 'tcp').toUpperCase() }}</span>
                <div class="conn-main">
                  <div class="conn-host-line">
                    <span class="conn-host" :title="c.destination">{{ c.destination || '—' }}</span>
                    <span v-if="c.protocol" class="meta-tag">{{ c.protocol }}</span>
                  </div>
                  <div class="conn-sub">
                    <span class="conn-chain" :title="c.chain?.join(' → ')">{{ (c.chain_names?.length ? c.chain_names : [c.outbound_name || c.outbound]).join(' → ') }}</span>
                    <span class="conn-sep">·</span>
                    <span>{{ c.source || '—' }}</span>
                  </div>
                </div>
                <div class="conn-stats">
                  <span class="conn-stat up" title="上传">↑ {{ fmtBytes(c.upload) }}</span>
                  <span class="conn-stat down" title="下载">↓ {{ fmtBytes(c.download) }}</span>
                  <span class="conn-stat dur" :title="c.state === 'closed' ? '持续时长' : '已持续'">{{ fmtDuration(c.duration_ms) }}</span>
                </div>
                <span class="conn-chev">{{ connExpanded[c.id] ? '▾' : '▸' }}</span>
                <button v-if="c.state === 'active'" class="small ghost danger conn-kill" title="断开此连接" @click.stop="disconnectOne(c)">断开</button>
              </div>

              <div v-if="connExpanded[c.id]" class="conn-detail">
                <div class="conn-grid">
                  <div class="cd-item"><span>目标</span><b>{{ c.destination || '—' }}</b></div>
                  <div class="cd-item"><span>域名</span><b>{{ c.domain || '—' }}</b></div>
                  <div class="cd-item"><span>目标 IP</span><b>{{ c.destination_ip || '—' }}</b></div>
                  <div class="cd-item"><span>端口</span><b>{{ c.port || '—' }}</b></div>
                  <div class="cd-item"><span>来源</span><b>{{ c.source || '—' }}</b></div>
                  <div class="cd-item"><span>来源 IP</span><b>{{ c.source_ip || '—' }}</b></div>
                  <div class="cd-item"><span>来源端口</span><b>{{ c.source_port || '—' }}</b></div>
                  <div class="cd-item"><span>网络</span><b>{{ (c.network || 'tcp').toUpperCase() }}</b></div>
                  <div class="cd-item"><span>入站</span><b>{{ c.inbound_type }}{{ c.inbound ? ' / ' + c.inbound : '' }}</b></div>
                  <div class="cd-item"><span>嗅探协议</span><b>{{ c.protocol || '—' }}</b></div>
                  <div class="cd-item"><span>出站</span><b>{{ c.outbound_name || c.outbound || '—' }}<template v-if="c.outbound_type"> ({{ c.outbound_type }})</template></b></div>
                  <div class="cd-item"><span>出站链</span><b>{{ (c.chain_names?.length ? c.chain_names : c.chain)?.join(' → ') || '—' }}</b></div>
                  <div class="cd-item wide"><span>匹配规则</span><b class="mono">{{ c.rule || '—' }}</b></div>
                  <div class="cd-item wide" v-if="c.action"><span>规则动作</span><b class="mono">{{ c.action }}</b></div>
                  <div class="cd-item" v-if="c.process"><span>进程</span><b>{{ c.process }}</b></div>
                  <div class="cd-item"><span>上传</span><b>{{ fmtBytes(c.upload) }} ({{ c.upload }} B)</b></div>
                  <div class="cd-item"><span>下载</span><b>{{ fmtBytes(c.download) }} ({{ c.download }} B)</b></div>
                  <div class="cd-item"><span>持续时长</span><b>{{ fmtDuration(c.duration_ms) }}</b></div>
                  <div class="cd-item"><span>开始时间</span><b>{{ fmtDateTime(c.created_at) }}</b></div>
                  <div class="cd-item" v-if="c.closed_at"><span>关闭时间</span><b>{{ fmtDateTime(c.closed_at) }}</b></div>
                  <div class="cd-item wide"><span>连接 ID</span><b class="mono">{{ c.id }}</b></div>
                </div>
              </div>
            </div>
          </div>
        </section>

        <!-- 订阅页 -->
        <section v-if="tab === 'sub'" class="panel scroll">
          <div class="card">
            <div class="card-title">订阅地址导入</div>
            <div class="form-grid">
              <div class="field">
                <label>订阅 URL</label>
                <input v-model="subUrl" placeholder="https://example.com/subscribe?token=…" @keyup.enter="importSub">
              </div>
              <div class="field">
                <label>名称（可选）</label>
                <input v-model="subName" placeholder="默认取域名">
              </div>
            </div>
            <div class="row gap" style="margin-top:12px">
              <button class="primary" :disabled="busy" @click="importSub">{{ busy ? '导入中…' : '导入订阅' }}</button>
              <span class="muted">支持 base64 链接列表、Clash YAML 订阅</span>
            </div>
          </div>

          <div v-if="sources.length" class="card">
            <div class="card-title">已导入的订阅</div>
            <div v-for="s in sources" :key="s.source" class="source-row">
              <div class="source-info">
                <template v-if="editingSource === s.source">
                  <input v-model="editingSourceName" class="source-rename-input"
                         @keyup.enter="commitRenameSource(s)"
                         @keyup.esc="editingSource = ''"
                         @blur="commitRenameSource(s)">
                </template>
                <div v-else class="source-name" @dblclick="startRenameSource(s)" title="双击重命名">{{ s.name }}</div>
                <div class="muted">{{ s.count }} 个节点</div>
              </div>
              <div class="row gap">
                <button class="small ghost icon-btn" @click="startRenameSource(s)" title="重命名"><i class="ri-edit-line"></i></button>
                <button class="small ghost danger" @click="removeSource(s)">移除</button>
              </div>
            </div>
          </div>

          <div class="card">
            <div class="card-title">分享链接导入</div>
            <textarea v-model="linkText" rows="7" placeholder="粘贴一条或多条分享链接，每行一条：
vless://…@host:443?security=reality&sni=…#名称
vmess://BASE64…
trojan://密码@host:443?…
ss://BASE64…@host:port#名称
hysteria2://密码@host:443?…
tuic://uuid:密码@host:443?…
anytls://密码@host:443?…"></textarea>
            <div class="row gap" style="margin-top:12px">
              <button class="primary" @click="importLinks">导入链接</button>
              <span class="muted">支持 vless / vmess / trojan / ss / hy2 / tuic / anytls</span>
            </div>
          </div>
        </section>

        <!-- 设置页 -->
        <section v-if="tab === 'settings' && settingsForm" class="panel scroll">
          <div class="card">
            <div class="card-title">基础设置</div>
            <div class="form-grid">
              <div class="field">
                <label>混合代理监听地址（HTTP + SOCKS5）</label>
                <input v-model="settingsForm.listen_addr" placeholder="127.0.0.1:7890">
              </div>
              <div class="field">
                <label>日志级别</label>
                <select v-model="settingsForm.log_level">
                  <option value="debug">debug</option>
                  <option value="info">info</option>
                  <option value="warn">warn</option>
                  <option value="error">error</option>
                </select>
              </div>
              <div class="field">
                <label>延迟测试 URL</label>
                <input v-model="settingsForm.test_url" placeholder="https://www.gstatic.com/generate_204">
              </div>
              <div class="field">
                <label>下行测速 URL</label>
                <input v-model="settingsForm.speed_test_url" placeholder="https://speed.cloudflare.com/__down?bytes=5242880">
              </div>
              <div class="field">
                <label>自动切换巡检间隔（分钟）</label>
                <input v-model.number="settingsForm.auto_switch_interval" type="number" min="1" max="1440">
              </div>
              <div class="field">
                <label>延迟测速并发数</label>
                <input v-model.number="settingsForm.delay_test_concurrency" type="number" min="1" max="512">
              </div>
              <div class="field">
                <label>下行测速并发数</label>
                <input v-model.number="settingsForm.speed_test_concurrency" type="number" min="1" max="512">
              </div>
              <div class="field">
                <label>后台实时延迟刷新间隔（秒，0 关闭）</label>
                <input v-model.number="settingsForm.auto_delay_interval" type="number" min="0" max="3600">
              </div>
              <div class="field">
                <label>界面主题</label>
                <select :value="theme" @change="setTheme($event.target.value)">
                  <option value="light">浅色</option>
                  <option value="dark">深色</option>
                </select>
              </div>
            </div>
            <div class="options-row">
              <label class="check"><input type="checkbox" v-model="settingsForm.system_proxy"> 启动代理时自动设置系统代理（关闭则仅启动本地引擎）</label>
              <label class="check" :title="state.git_proxy ? 'git config --global → ' + state.git_proxy_url : 'git config --global http.proxy / https.proxy'">
                <input type="checkbox" :checked="!!settings.git_proxy" @change="toggleGitProxy($event.target.checked)">
                Git 代理（立即写入 git config --global http.proxy / https.proxy，启动代理时自动应用）
              </label>
              <label class="check"><input type="checkbox" v-model="settingsForm.auto_start"> 启动应用时自动运行代理</label>
              <label class="check"><input type="checkbox" v-model="settingsForm.auto_launch"> 开机自启动（随系统登录自动运行本程序）</label>
              <label class="check"><input type="checkbox" v-model="settingsForm.silent_start"> 静默启动（启动时不显示主窗口，仅在系统托盘运行）</label>
              <label class="check"><input type="checkbox" v-model="settingsForm.auto_switch_best"> 自动切换最佳节点（定时巡检，选速度/延迟最优的节点）</label>
              <label class="check"><input type="checkbox" v-model="settingsForm.hide_invalid"> 隐藏测速失效的节点</label>
              <label class="check"><input type="checkbox" v-model="settingsForm.auto_check_update"> 启动时自动检查更新</label>
              <label class="check"><input type="checkbox" v-model="settingsForm.clash_api"> 开启 Clash API（供第三方面板使用）</label>
            </div>
            <div v-if="settingsForm.clash_api" class="form-grid" style="margin-top:10px">
              <div class="field">
                <label>Clash API 监听地址</label>
                <input v-model="settingsForm.clash_api_addr" placeholder="127.0.0.1:9090">
              </div>
              <div class="field">
                <label>Clash API 密钥（可选）</label>
                <input v-model="settingsForm.clash_api_secret" placeholder="留空表示无鉴权">
              </div>
            </div>
          </div>

          <div class="row gap">
            <button class="primary" @click="saveSettings">保存设置</button>
            <button class="ghost" @click="syncSettingsForm">重置</button>
            <button class="ghost" @click="api.OpenDataDir()">打开数据目录</button>
            <button class="ghost" @click="openConfigFile" title="生成当前 sing-box 配置并在文件管理器中定位">打开配置文件位置</button>
          </div>
        </section>

        <!-- 规则页 -->
        <section v-if="tab === 'rules'" class="panel scroll">
          <div class="panel-head">
            <div class="panel-title">规则</div>
          </div>

          <div class="card">
            <div class="card-title">智能分流</div>
            <label class="check">
              <input type="checkbox" :checked="!!settings.smart_route" :disabled="rulesSaving"
                     @change="toggleSmartRoute($event.target.checked)">
              启用内置国内域名/IP 规则集（国内站点直连、国外站点走代理）
            </label>
            <div class="hint" style="margin-top:8px">
              规则模式下按 geosite-cn（国内域名）、geosite-geolocation-!cn（国外域名）、geoip-cn（国内 IP）三个规则集分流，规则集随程序内置并自动更新。关闭后仅按下方直连域名后缀分流。仅规则模式生效。
            </div>
          </div>

          <div class="card">
            <div class="card-title">直连域名（每行一个后缀）</div>
            <textarea v-model="rulesDirectText" rows="12" spellcheck="false"></textarea>
            <div class="hint" style="margin-top:8px">在智能分流基础上追加直连的域名后缀（如 example.com）；匹配这些后缀的流量直连，IP 为私有地址的连接也会直连。仅规则模式生效。</div>
            <div class="row gap" style="margin-top:12px">
              <button class="primary" :disabled="rulesSaving" @click="saveDirectDomains">保存规则</button>
              <button class="ghost" :disabled="rulesSaving" @click="resetDirectDomains">恢复默认</button>
              <button class="ghost" :disabled="rulesSaving" @click="syncRulesForm">重置</button>
            </div>
          </div>
        </section>

        <!-- 日志页 -->
        <section v-if="tab === 'logs'" class="panel">
          <div class="panel-head">
            <div class="panel-title">日志</div>
            <div class="row gap">
              <select v-model="logLevel" style="width:110px">
                <option value="all">全部级别</option>
                <option value="info">info</option>
                <option value="warn">warn</option>
                <option value="error">error</option>
                <option value="debug">debug</option>
              </select>
              <input v-model="logKeywords" placeholder="过滤关键字…" style="width:200px">
              <button class="small" @click="refreshLogs">刷新</button>
              <button class="small ghost danger" @click="clearLogs">清空</button>
            </div>
          </div>
          <div ref="logBox" class="log-box">
            <div v-for="(l, i) in filteredLogs" :key="i" class="log-line" :class="'lv-' + l.level">
              <span class="log-time">{{ l.time }}</span>
              <span class="log-level">{{ l.level.toUpperCase() }}</span>
              <span class="log-msg">{{ l.msg }}</span>
            </div>
            <div v-if="filteredLogs.length === 0" class="muted" style="padding:20px">暂无日志</div>
          </div>
        </section>

        <!-- 关于页 -->
        <section v-if="tab === 'about'" class="panel scroll">
          <div class="panel-head">
            <div class="panel-title">关于</div>
          </div>

          <div class="card about-hero">
            <img class="about-logo" :src="appIcon" alt="cuntrubo">
            <div class="about-head">
              <div class="about-name">{{ about.name }} <span class="about-ver">v{{ about.version }}</span></div>
              <div class="about-desc">{{ about.desc }}</div>
            </div>
          </div>

          <div class="card">
            <div class="card-title">版本信息</div>
            <div class="about-rows">
              <div class="about-row"><span>应用版本</span><b>v{{ about.version }}</b></div>
              <div class="about-row"><span>代理内核</span><b>sing-box {{ about.core }}</b></div>
              <div class="about-row">
                <span>数据目录</span>
                <b class="mono about-path" :title="about.dataDir">{{ about.dataDir }}</b>
                <button class="small ghost" @click="copyText(about.dataDir)">复制</button>
                <button class="small ghost" @click="api.OpenDataDir()">打开</button>
              </div>
            </div>
          </div>

          <div class="card">
            <div class="card-title">软件更新</div>
            <div class="update-row">
              <button class="small" :disabled="updateState?.checking || updateState?.downloading" @click="checkUpdate(true)">
                {{ updateState?.checking ? '检查中…' : '检查更新' }}
              </button>
              <span v-if="updateState?.error" class="update-msg error">{{ updateState.error }}</span>
              <span v-else-if="updateState?.has_update" class="update-msg">
                发现新版本 <b>v{{ updateState.latest_version }}</b><template v-if="updateState.downloaded">（已下载）</template>
              </span>
              <span v-else-if="updateState?.checked_at" class="update-msg ok">当前已是最新版本</span>
              <span v-else class="update-msg">更新源：GitHub Releases</span>
            </div>
            <template v-if="updateState?.has_update">
              <div v-if="updateState.notes" class="update-notes">{{ updateState.notes }}</div>
              <div class="row gap" style="margin-top:10px">
                <button class="primary" :disabled="updateState.downloading" @click="downloadUpdate">
                  {{ updateState.downloading ? '下载中…' : (updateState.downloaded ? '重新下载' : '下载更新') }}
                </button>
                <button v-if="updateState.downloaded" class="primary" :disabled="updateState.downloading" @click="installUpdate">重启并安装</button>
                <button class="ghost" @click="openURL(updateState.release_url)">查看发布页</button>
              </div>
              <div v-if="updateState.downloading" class="update-progress">
                <div class="update-progress-bar" :style="{ width: Math.max(updateState.progress || 0, 0) + '%' }"></div>
              </div>
              <div v-if="updateState.downloading" class="hint" style="margin-top:6px">
                <template v-if="updateState.progress >= 0">{{ updateState.progress }}% · </template>
                {{ fmtBytes(updateState.downloaded_bytes) }}<template v-if="updateState.total_bytes > 0"> / {{ fmtBytes(updateState.total_bytes) }}</template>
              </div>
              <div class="hint" style="margin-top:8px">
                更新包下载后会自动校验 SHA-256；安装时自动替换程序并重启（代理状态会恢复），若新版本启动失败会自动回滚到旧版本。
              </div>
            </template>
          </div>

          <div class="card">
            <div class="card-title">相关链接</div>
            <div class="about-links">
              <button class="small" @click="openURL('https://github.com/pengcunfu/cuntrubo')">项目主页</button>
              <button class="small" @click="openURL('https://github.com/pengcunfu/cuntrubo/releases')">更新日志 / 发布页</button>
              <button class="small" @click="openURL('https://sing-box.sagernet.org/')">sing-box 文档</button>
              <button class="small" @click="openURL('https://github.com/SagerNet/sing-box')">sing-box 源码</button>
            </div>
          </div>

          <div class="card">
            <div class="card-title">系统托盘</div>
            <div class="hint" style="line-height:1.7">
              关闭窗口后程序会隐藏到系统托盘继续运行，代理不会中断。<br>
              托盘图标：<b>蓝色</b> = 代理运行中，<b>灰色</b> = 已停止。<br>
              单击托盘图标或右键选择「显示主窗口」可重新打开；右键菜单可直接启动/停止代理、切换系统代理与 Git 代理；选择「退出」才会真正退出并清理系统代理。
            </div>
          </div>
        </section>
    </main>
    </div>

    <!-- 底部状态条 -->
    <footer class="statusbar">
      <button class="sb-btn sb-ver" @click="switchTab('about')" :title="updateState?.has_update ? '发现新版本 v' + updateState.latest_version + '，点击查看' : '关于 cuntrubo'">
        v{{ state.version }}<span v-if="updateState?.has_update" class="sb-update-dot"></span>
      </button>
      <span class="sb-sep"></span>
      <span v-if="running" class="sb-rates">
        <span>↑ {{ fmtRate(status.traffic?.up_rate) }}</span>
        <span>↓ {{ fmtRate(status.traffic?.down_rate) }}</span>
      </span>
      <span class="sb-spacer"></span>
      <span class="sb-kv"><i>累计流量</i><b>↑{{ fmtBytes(status.traffic?.up_total) }} ↓{{ fmtBytes(status.traffic?.down_total) }}</b></span>
    </footer>

    <!-- 节点编辑弹窗 -->
    <div v-if="showEditor" class="modal-mask" @click.self="showEditor = false">
      <div class="modal">        <div class="modal-head">
          <div>{{ editing ? '编辑节点' : '添加节点' }}</div>
          <button class="small ghost" @click="showEditor = false">✕</button>
        </div>
        <div class="modal-body">
          <div class="form-grid">
            <div class="field">
              <label>名称</label>
              <input v-model="form.name" placeholder="给节点起个名字">
            </div>
            <div class="field">
              <label>类型</label>
              <select v-model="form.type">
                <option value="vless">VLESS</option>
                <option value="vmess">VMess</option>
                <option value="trojan">Trojan</option>
                <option value="shadowsocks">Shadowsocks</option>
                <option value="hysteria2">Hysteria2</option>
                <option value="tuic">TUIC</option>
                <option value="anytls">AnyTLS</option>
              </select>
            </div>
            <div class="field" style="grid-column: span 2">
              <label>服务器</label>
              <input v-model="form.server" placeholder="example.com 或 IP">
            </div>
            <div class="field">
              <label>端口</label>
              <input v-model.number="form.port" type="number" min="1" max="65535">
            </div>
            <div v-if="typeNeeds.uuid" class="field">
              <label>UUID</label>
              <input v-model="form.uuid" placeholder="xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx">
            </div>
            <div v-if="typeNeeds.password" class="field">
              <label>密码</label>
              <input v-model="form.password" type="text">
            </div>
            <div v-if="typeNeeds.method" class="field">
              <label>加密方式</label>
              <select v-model="form.method">
                <option>aes-128-gcm</option><option>aes-256-gcm</option>
                <option>chacha20-ietf-poly1305</option><option>xchacha20-ietf-poly1305</option>
                <option>2022-blake3-aes-128-gcm</option><option>2022-blake3-aes-256-gcm</option>
                <option>2022-blake3-chacha20-poly1305</option>
              </select>
            </div>
            <div v-if="typeNeeds.flow" class="field">
              <label>Flow</label>
              <input v-model="form.flow" placeholder="xtls-rprx-vision（可选）">
            </div>
            <div v-if="typeNeeds.alterId" class="field">
              <label>Alter ID</label>
              <input v-model.number="form.alter_id" type="number" min="0">
            </div>
            <div v-if="typeNeeds.security" class="field">
              <label>VMess 加密</label>
              <select v-model="form.security">
                <option value="auto">auto</option><option value="aes-128-gcm">aes-128-gcm</option>
                <option value="chacha20-poly1305">chacha20-poly1305</option><option value="none">none</option>
              </select>
            </div>
          </div>

          <div v-if="typeNeeds.tls" class="form-grid" style="margin-top:6px">
            <label class="check" style="grid-column: span 2"><input type="checkbox" v-model="form.tls"> 启用 TLS</label>
            <div class="field">
              <label>SNI</label>
              <input v-model="form.sni" placeholder="默认同服务器地址">
            </div>
            <div class="field">
              <label>ALPN（逗号分隔）</label>
              <input v-model="form.alpn" placeholder="h2,http/1.1（可选）">
            </div>
            <div class="field">
              <label>uTLS 指纹</label>
              <select v-model="form.fingerprint">
                <option value="">无</option><option value="chrome">chrome</option>
                <option value="firefox">firefox</option><option value="safari">safari</option>
                <option value="edge">edge</option><option value="ios">ios</option>
                <option value="android">android</option><option value="random">random</option>
              </select>
            </div>
            <div class="field">
              <label>&nbsp;</label>
              <label class="check"><input type="checkbox" v-model="form.insecure"> 跳过证书校验</label>
            </div>
            <div class="field">
              <label>Reality 公钥</label>
              <input v-model="form.public_key" placeholder="可选">
            </div>
            <div class="field">
              <label>Reality Short ID</label>
              <input v-model="form.short_id" placeholder="可选">
            </div>
          </div>

          <div v-if="typeNeeds.transport" class="form-grid" style="margin-top:6px">
            <div class="field">
              <label>传输层</label>
              <select v-model="form.network">
                <option value="tcp">tcp</option><option value="ws">ws</option>
                <option value="grpc">grpc</option><option value="h2">h2</option>
              </select>
            </div>
            <div v-if="form.network === 'ws' || form.network === 'h2'" class="field">
              <label>路径 Path</label>
              <input v-model="form.path" placeholder="/">
            </div>
            <div v-if="form.network === 'ws' || form.network === 'h2'" class="field">
              <label>Host</label>
              <input v-model="form.host" placeholder="可选">
            </div>
            <div v-if="form.network === 'grpc'" class="field">
              <label>Service Name</label>
              <input v-model="form.service_name">
            </div>
          </div>

          <div v-if="typeNeeds.obfs" class="form-grid" style="margin-top:6px">
            <div class="field">
              <label>混淆类型</label>
              <select v-model="form.obfs_type">
                <option value="">无</option><option value="salamander">salamander</option>
              </select>
            </div>
            <div class="field">
              <label>混淆密码</label>
              <input v-model="form.obfs_pass">
            </div>
          </div>

          <div v-if="typeNeeds.tuic" class="form-grid" style="margin-top:6px">
            <div class="field">
              <label>拥塞控制</label>
              <select v-model="form.congestion">
                <option value="">默认</option><option value="bbr">bbr</option>
                <option value="cubic">cubic</option><option value="new_reno">new_reno</option>
              </select>
            </div>
            <div class="field">
              <label>UDP 中继模式</label>
              <select v-model="form.udp_relay">
                <option value="">默认</option><option value="native">native</option><option value="quic">quic</option>
              </select>
            </div>
          </div>

          <div v-if="typeNeeds.multiplex" style="margin-top:8px">
            <label class="check"><input type="checkbox" v-model="form.multiplex"> 启用多路复用（h2mux）</label>
          </div>
        </div>
        <div class="modal-foot">
          <button class="ghost" @click="showEditor = false">取消</button>
          <button class="primary" @click="saveProfile">保存</button>
        </div>
      </div>
    </div>

    <!-- Toast -->
    <transition name="toast">
      <div v-if="toast" class="toast" :class="'toast-' + toast.type">{{ toast.msg }}</div>
    </transition>
  </div>
</template>

<style scoped>
.loading { height: 100%; display: flex; align-items: center; justify-content: center; color: var(--text-2); }

.layout { height: 100%; display: flex; flex-direction: column; }
.layout-body { flex: 1; min-height: 0; display: flex; }

/* 底部状态条 */
.statusbar {
  flex-shrink: 0; height: 32px;
  display: flex; align-items: center; gap: 8px;
  padding: 0 10px;
  background: var(--bg-2);
  border-top: 1px solid var(--border);
  font-size: 12px; color: var(--text-2);
  white-space: nowrap; overflow-x: auto; overflow-y: hidden;
  scrollbar-width: none;
}
.statusbar::-webkit-scrollbar { display: none; }
.sb-btn {
  display: inline-flex; align-items: center; gap: 4px; flex-shrink: 0;
  height: 22px; padding: 0 7px;
  background: transparent; border: 1px solid transparent; border-radius: 5px;
  color: var(--text-2); font-size: 12px; line-height: 1;
}
.sb-btn:hover { background: var(--hover-bg); border-color: transparent; color: var(--text); }
.sb-btn.danger { color: var(--danger-text); border-color: var(--border); }
.sb-btn.danger:hover { background: var(--danger-hover-bg); border-color: var(--danger-hover-border); color: var(--danger-text); }
.sb-btn.primary { background: var(--accent); border-color: var(--accent); color: #fff; }
.sb-btn.primary:hover { background: var(--accent-2); border-color: var(--accent-2); color: #fff; }
.sb-ver { font-variant-numeric: tabular-nums; }
.sb-update-dot { display: inline-block; width: 6px; height: 6px; border-radius: 50%; background: var(--accent); margin-left: 2px; }
.sb-sep { width: 1px; height: 14px; background: var(--border); flex-shrink: 0; }
.sb-rates { display: inline-flex; gap: 10px; flex-shrink: 0; color: var(--text); font-variant-numeric: tabular-nums; }
.sb-spacer { flex: 1; min-width: 8px; }
.sb-kv { display: inline-flex; align-items: center; gap: 4px; flex-shrink: 0; }
.sb-kv i { font-style: normal; color: var(--text-2); }
.sb-kv b { font-weight: 500; color: var(--text); font-variant-numeric: tabular-nums; }
.sidebar-foot {
  margin-top: auto;
  display: flex; flex-direction: column; gap: 10px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.side-proxy { width: 100%; height: 32px; padding: 0 10px; border-radius: 8px; font-size: 13px; font-weight: 500; }

/* 布局 */
.sidebar {
  width: 176px; flex-shrink: 0;
  padding: 14px 10px;
  border-right: 1px solid var(--border);
  display: flex; flex-direction: column; gap: 12px;
  overflow: hidden;
}
/* 关于页 */
.about-hero { display: flex; align-items: center; gap: 16px; }
.about-logo { width: 64px; height: 64px; flex-shrink: 0; }
.about-head { min-width: 0; }
.about-name { font-size: 20px; font-weight: 600; display: flex; align-items: baseline; gap: 8px; }
.about-ver { font-size: 13px; font-weight: 500; color: var(--text-2); font-variant-numeric: tabular-nums; }
.about-desc { margin-top: 6px; font-size: 13px; color: var(--text-2); line-height: 1.6; }
.about-rows { display: flex; flex-direction: column; gap: 2px; }
.about-row { display: flex; align-items: center; gap: 8px; padding: 6px 0; font-size: 13px; border-top: 1px solid var(--border); }
.about-row:first-child { border-top: none; }
.about-row > span { color: var(--text-2); width: 88px; flex-shrink: 0; }
.about-row > b { font-weight: 500; }
.about-path { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: "Cascadia Mono", Consolas, monospace; font-size: 12px; user-select: text; }
.about-links { display: flex; gap: 8px; flex-wrap: wrap; }
/* 软件更新 */
.update-row { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.update-msg { font-size: 13px; color: var(--text-2); }
.update-msg.ok { color: var(--green); }
.update-msg.error { color: var(--danger-text); }
.update-notes {
  margin-top: 10px; padding: 10px 12px; border-radius: 8px;
  background: var(--bg-3); border: 1px solid var(--border);
  font-size: 12.5px; line-height: 1.6; white-space: pre-wrap;
  max-height: 160px; overflow: auto; user-select: text;
}
.update-progress { margin-top: 10px; height: 6px; border-radius: 3px; background: var(--bg-3); overflow: hidden; }
.update-progress-bar { height: 100%; background: var(--accent); transition: width .2s; }
/* 路由模式切换 */
.mode-seg {
  display: inline-flex; align-items: center; gap: 2px; flex-shrink: 0;
  padding: 2px; border-radius: 7px;
  background: var(--bg-3); border: 1px solid var(--border);
}
.mode-seg button {
  padding: 2px 10px; font-size: 12px; line-height: 1.5; border-radius: 5px;
  background: transparent; border: 1px solid transparent; color: var(--text-2);
}
.mode-seg button:hover { background: transparent; border-color: transparent; color: var(--text); }
.mode-seg button.active { background: var(--accent-soft); border-color: var(--accent-border-soft); color: var(--accent); font-weight: 600; }
.nav { display: flex; flex-direction: column; gap: 4px; }
.nav-item {
  display: flex; align-items: center; justify-content: space-between;
  padding: 9px 12px; border-radius: 8px;
  background: transparent; border: none; text-align: left; color: var(--text-2);
}
.nav-item:hover { background: var(--bg-3); color: var(--text); }
.nav-item.active { background: var(--accent-soft); color: var(--accent); font-weight: 600; }
.nav-main { display: flex; align-items: center; gap: 10px; min-width: 0; }
.nav-ico { font-size: 17px; line-height: 1; flex-shrink: 0; }
.nav-label { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.badge {
  font-size: 11px; padding: 1px 7px; border-radius: 10px;
  background: var(--bg-3); color: var(--text-2);
}
.nav-item.active .badge { background: var(--accent-soft-strong); color: var(--accent); }

.hint { font-size: 12px; color: var(--text-2); margin-top: 8px; }

/* 主区域 */
.main { flex: 1; min-width: 0; display: flex; flex-direction: column; }
.panel { flex: 1; min-height: 0; display: flex; flex-direction: column; padding: 18px 22px; gap: 14px; }
.panel.scroll { overflow-y: auto; }
.panel-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-shrink: 0; }
.panel-title { font-size: 17px; font-weight: 600; }
.muted { color: var(--text-2); font-size: 12px; }
.row { display: flex; align-items: center; }
.row.gap { gap: 8px; }

/* 工具栏 */
.toolbar { display: flex; align-items: center; gap: 8px; flex-shrink: 0; flex-wrap: wrap; }
.tool-group { display: flex; align-items: center; gap: 6px; }
.tool-label { font-size: 12px; color: var(--text-2); }
.tool-select { width: 150px; padding: 4px 8px; font-size: 12px; }
.tool-spacer { flex: 1; }
button.toggle { background: transparent; color: var(--text-2); }
button.toggle.on { color: var(--accent); border-color: var(--accent-border-soft); background: var(--accent-soft); }
.test-progress { font-size: 12px; color: var(--text-2); font-variant-numeric: tabular-nums; }
.test-progress .tp-ok { color: var(--green); margin-left: 4px; }
.test-progress .tp-fail { color: var(--red); margin-left: 4px; }
.progress-bar { height: 4px; border-radius: 2px; background: var(--bg-3); overflow: hidden; flex-shrink: 0; }
.progress-fill { height: 100%; background: var(--accent); transition: width .2s; }

/* 节点列表 */
.node-list { flex: 1; overflow-y: auto; display: flex; flex-direction: column; gap: 8px; padding-right: 4px; }
.empty { padding: 60px 20px; text-align: center; color: var(--text-2); display: flex; flex-direction: column; gap: 8px; align-items: center; }
.empty-ico { font-size: 40px; opacity: .4; }

.node {
  display: flex; align-items: center; gap: 12px;
  padding: 11px 14px;
  background: var(--bg-2); border: 1px solid var(--border); border-radius: var(--radius);
  cursor: pointer; transition: border-color .15s, background .15s;
}
.node:hover { border-color: var(--border-hover); background: var(--bg-3); }
.node.selected { border-color: var(--accent); background: var(--accent-soft); }
.node.invalid { opacity: .6; }
.node-rank { width: 22px; text-align: right; font-size: 11px; color: var(--text-2); flex-shrink: 0; font-variant-numeric: tabular-nums; }
.node-name-line { display: flex; align-items: baseline; gap: 10px; min-width: 0; }
.node-name-line .node-name { flex: 0 1 auto; min-width: 0; }
.delay-val, .speed-val { font-size: 12px; font-variant-numeric: tabular-nums; white-space: nowrap; flex-shrink: 0; }
.delay-val { color: var(--text-2); min-width: 54px; text-align: right; }
.speed-val { font-weight: 600; min-width: 70px; text-align: right; }
.delay-val.good, .speed-val.good { color: var(--green); }
.delay-val.mid, .speed-val.mid { color: var(--yellow); }
.delay-val.slow, .speed-val.slow { color: var(--orange); }
.delay-val.bad { color: var(--red); }
.node-radio {
  width: 17px; height: 17px; border-radius: 50%; border: 2px solid var(--radio-border);
  display: flex; align-items: center; justify-content: center; flex-shrink: 0;
}
.node.selected .node-radio { border-color: var(--accent); }
.node-radio span { width: 9px; height: 9px; border-radius: 50%; background: var(--accent); }
.kind-tag {
  flex-shrink: 0; min-width: 62px; text-align: center;
  font-size: 11px; font-weight: 600; padding: 2px 7px;
  border: 1px solid; border-radius: 5px; opacity: .95;
}
.node-main { flex: 1; min-width: 0; }
.node-name { font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.node-meta { color: var(--text-2); font-size: 12px; margin-top: 2px; display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
.meta-tag { font-size: 10px; padding: 0 5px; border-radius: 3px; background: var(--bg-3); border: 1px solid var(--border); color: var(--text-2); }
.meta-tag.src { color: var(--yellow); border-color: var(--yellow-border); }
.meta-tag.region-tag {
  display: inline-flex; align-items: center; gap: 3px;
  color: var(--text-2); font-weight: 500;
}
.meta-tag.region-tag .fi { font-size: 11px; border-radius: 1px; flex-shrink: 0; }
.delay { min-width: 62px; text-align: right; font-size: 12px; font-variant-numeric: tabular-nums; }
.delay.good { color: var(--green); }
.delay.mid { color: var(--yellow); }
.delay.slow { color: var(--orange); }
.delay.bad { color: var(--red); }
.node-actions { display: flex; gap: 4px; flex-shrink: 0; }

/* 搜索与筛选 */
.tool-select.narrow { width: 124px; }
.search-input { width: 170px; padding: 4px 9px; font-size: 12px; border-radius: 5px; }
.nodes-body { flex: 1; min-height: 0; display: flex; gap: 12px; }
.nodes-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 8px; }

/* 分组视图 */
.group { display: flex; flex-direction: column; gap: 6px; }
.group-head {
  position: sticky; top: 0; z-index: 2;
  display: flex; align-items: center; gap: 6px;
  padding: 5px 4px; margin: 0 -4px;
  background: var(--bg);
  border-bottom: 1px solid var(--border);
  cursor: pointer; user-select: none;
}
.group-chev { width: 12px; font-size: 11px; color: var(--text-2); transition: transform .15s; display: inline-block; }
.group-chev.open { transform: rotate(90deg); }
.group-flag { font-size: 15px; line-height: 1; }
.group-flag.fi { border-radius: 2px; }
.group-name { font-size: 13px; font-weight: 600; }
.group-count {
  font-size: 11px; padding: 0 6px; border-radius: 9px; line-height: 1.6;
  background: var(--bg-3); color: var(--text-2); font-variant-numeric: tabular-nums;
}
.group-best { font-size: 11px; font-variant-numeric: tabular-nums; }
.group-best.good { color: var(--green); }
.group-best.mid { color: var(--yellow); }
.group-best.slow { color: var(--orange); }
.group-grid {
  display: grid; grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
}
.g-node {
  position: relative;
  display: flex; align-items: center; gap: 8px;
  padding: 6px 9px; min-height: 42px;
  background: var(--bg-2); border: 1px solid var(--border); border-radius: 8px;
  cursor: pointer; transition: border-color .15s, background .15s;
}
.g-node:hover { border-color: var(--border-hover); background: var(--bg-3); }
.g-node.selected { border-color: var(--accent); background: var(--accent-soft); }
.g-node.invalid { opacity: .55; }
.g-node .node-radio { width: 15px; height: 15px; border-width: 1.5px; }
.g-node .node-radio span { width: 7px; height: 7px; }
.g-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.g-name { display: flex; align-items: center; gap: 4px; min-width: 0; font-size: 13px; font-weight: 500; line-height: 1.3; white-space: nowrap; }
.g-flag { font-size: 12px; border-radius: 1px; flex-shrink: 0; }
.g-region { color: var(--text-2); flex-shrink: 0; }
.g-name-text { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.g-meta { display: flex; align-items: center; gap: 4px; overflow: hidden; white-space: nowrap; }
.g-kind { font-size: 10px; font-weight: 600; flex-shrink: 0; }
.g-meta .meta-tag { flex-shrink: 0; }
.g-metrics {
  display: flex; flex-direction: column; align-items: flex-end; gap: 1px;
  flex-shrink: 0; transition: opacity .12s;
}
.g-metrics .delay-val, .g-metrics .speed-val { min-width: 0; text-align: right; font-size: 11px; line-height: 1.35; }
.g-actions {
  position: absolute; right: 6px; top: 50%; transform: translateY(-50%);
  display: flex; gap: 2px; padding: 2px 3px; border-radius: 6px;
  background: var(--bg-2); border: 1px solid var(--border);
  opacity: 0; pointer-events: none; transition: opacity .12s;
}
.g-node:hover .g-actions { opacity: 1; pointer-events: auto; }
.g-node:hover .g-metrics { opacity: 0; }
.g-actions .icon-btn { width: 24px; height: 22px; font-size: 13px; }

/* 卡片表单 */
.card { background: var(--bg-2); border: 1px solid var(--border); border-radius: var(--radius); padding: 16px; flex-shrink: 0; }
.card-title { font-weight: 600; margin-bottom: 12px; }
.form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.field { display: flex; flex-direction: column; gap: 5px; }
.field label { font-size: 12px; color: var(--text-2); }
.options-row { display: flex; flex-direction: column; gap: 8px; margin-top: 14px; }
.check { display: flex; align-items: center; gap: 7px; font-size: 13px; cursor: pointer; }
.check input { width: auto; }
.source-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 8px 0; border-top: 1px solid var(--border); }
.source-row:first-of-type { border-top: none; }
.source-info { flex: 1; min-width: 0; }
.source-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; cursor: text; }
.source-rename-input { max-width: 360px; padding: 4px 8px; font-size: 14px; border-radius: 5px; }

/* 日志 */
.log-box {
  flex: 1; overflow-y: auto;
  background: var(--log-bg); border: 1px solid var(--border); border-radius: var(--radius);
  padding: 10px 12px;
  font-family: "Cascadia Mono", "JetBrains Mono", Consolas, monospace; font-size: 12px;
  user-select: text;
}
.log-line { display: flex; gap: 10px; padding: 2px 0; line-height: 1.5; }
.log-time { color: var(--log-time); flex-shrink: 0; }
.log-level { width: 46px; flex-shrink: 0; font-weight: 600; }
.log-msg { white-space: pre-wrap; word-break: break-all; }
.lv-info .log-level { color: var(--log-info); }
.lv-warn .log-level { color: var(--yellow); }
.lv-error .log-level { color: var(--red); }
.lv-debug .log-level { color: var(--text-2); }

/* 弹窗 */
.modal-mask {
  position: fixed; inset: 0; background: var(--mask);
  display: flex; align-items: center; justify-content: center; z-index: 50;
}
.modal {
  width: 620px; max-width: calc(100vw - 60px); max-height: calc(100vh - 80px);
  background: var(--bg-2); border: 1px solid var(--border); border-radius: 12px;
  display: flex; flex-direction: column;
}
.modal.wide { width: 780px; }
.modal-head { display: flex; align-items: center; justify-content: space-between; padding: 14px 18px; border-bottom: 1px solid var(--border); font-weight: 600; }
.modal-body { padding: 16px 18px; overflow-y: auto; display: flex; flex-direction: column; gap: 10px; }
.modal-foot { display: flex; justify-content: flex-end; gap: 10px; padding: 12px 18px; border-top: 1px solid var(--border); }

/* 连接详情 */
.conn-head { display: flex; align-items: baseline; gap: 10px; }
.conn-head-count { font-size: 12px; font-weight: 400; color: var(--text-2); }
.conn-tabs {
  display: flex; align-items: center; gap: 4px; flex-shrink: 0;
  padding: 0 0 10px; border-bottom: 1px solid var(--border);
}
.conn-tab {
  display: flex; align-items: center; gap: 6px;
  padding: 5px 12px; border-radius: 7px; font-size: 13px;
  background: transparent; border: 1px solid transparent; color: var(--text-2);
}
.conn-tab:hover { background: var(--hover-bg); color: var(--text); }
.conn-tab.active { background: var(--accent-soft); border-color: var(--accent-border-soft); color: var(--accent); font-weight: 600; }
.conn-tab-badge {
  font-size: 11px; font-weight: 500; padding: 1px 7px; border-radius: 10px;
  background: var(--bg-3); color: var(--text-2); font-variant-numeric: tabular-nums;
}
.conn-tab.active .conn-tab-badge { background: var(--accent-soft-strong); color: var(--accent); }
.conn-body {
  flex: 1; min-height: 0; overflow-y: auto;
  display: flex; flex-direction: column; gap: 6px;
  padding: 0 2px 2px 0;
}
.conn-empty { padding: 40px 0; text-align: center; font-size: 13px; }
.conn-row {
  border: 1px solid var(--border); border-radius: 8px;
  background: var(--bg-2); transition: border-color .15s;
}
.conn-row.open { border-color: var(--border-hover); }
.conn-summary { display: flex; align-items: center; gap: 10px; padding: 9px 12px; cursor: pointer; border-radius: 8px; }
.conn-summary:hover { background: var(--hover-bg); }
.conn-net {
  flex-shrink: 0; width: 44px; text-align: center;
  font-size: 10px; font-weight: 700; letter-spacing: .3px;
  padding: 2px 0; border-radius: 4px;
}
.conn-net.tcp { color: var(--kind-vless, var(--accent)); background: var(--accent-soft); }
.conn-net.udp { color: var(--orange); background: rgba(201,98,26,.12); }
.conn-main { flex: 1; min-width: 0; }
.conn-host-line { display: flex; align-items: center; gap: 8px; min-width: 0; }
.conn-host { font-weight: 500; font-size: 13px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.conn-sub {
  display: flex; align-items: center; gap: 6px; min-width: 0;
  margin-top: 2px; font-size: 12px; color: var(--text-2);
}
.conn-chain { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.conn-sep { opacity: .5; }
.conn-sub > span:last-child { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.conn-stats { display: flex; align-items: center; gap: 12px; flex-shrink: 0; font-size: 12px; font-variant-numeric: tabular-nums; }
.conn-stat { white-space: nowrap; color: var(--text); }
.conn-stat.up { color: var(--accent); min-width: 70px; text-align: right; }
.conn-stat.down { color: var(--green); min-width: 70px; text-align: right; }
.conn-stat.dur { color: var(--text-2); min-width: 64px; text-align: right; }
.conn-chev { flex-shrink: 0; width: 14px; text-align: center; color: var(--text-2); font-size: 11px; }
.conn-kill { flex-shrink: 0; }
.conn-detail {
  padding: 2px 12px 12px 66px;
  border-top: 1px solid var(--border);
  margin-top: 2px;
  padding-top: 10px;
}
.conn-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px 18px; }
.cd-item { display: flex; flex-direction: column; gap: 2px; min-width: 0; user-select: text; }
.cd-item.wide { grid-column: 1 / -1; }
.cd-item > span { font-size: 11px; color: var(--text-2); }
.cd-item > b { font-weight: 500; font-size: 12px; word-break: break-all; }
.cd-item > b.mono { font-family: "Cascadia Mono", Consolas, monospace; font-size: 11.5px; }

/* Toast */
.toast {
  position: fixed; left: 50%; bottom: 44px; transform: translateX(-50%);
  padding: 9px 20px; border-radius: 8px; z-index: 99;
  background: var(--bg-3); border: 1px solid var(--border);
  box-shadow: 0 8px 24px var(--shadow); font-size: 13px;
}
.toast-error { border-color: var(--red-border); color: var(--toast-error); }
.toast-warn { border-color: var(--yellow-border); color: var(--toast-warn); }
.toast-enter-active, .toast-leave-active { transition: opacity .2s, transform .2s; }
.toast-enter-from, .toast-leave-to { opacity: 0; transform: translate(-50%, 8px); }
</style>
