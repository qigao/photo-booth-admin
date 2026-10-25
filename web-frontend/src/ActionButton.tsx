import { forwardRef, type ButtonHTMLAttributes } from 'react'

type Icon = 'add' | 'refresh' | 'edit' | 'delete' | 'view' | 'save' | 'close' | 'back' | 'next' | 'settings' | 'check' | 'print' | 'link' | 'filter' | 'menu' | 'key'
const paths: Record<Icon, string> = {
  add: 'M12 5v14M5 12h14', refresh: 'M20 7v5h-5M4 17v-5h5M6 7a7 7 0 0 1 12-2l2 3M4 16l2 3a7 7 0 0 0 12-2',
  edit: 'm4 16-1 5 5-1L20 8l-4-4L4 16ZM14 6l4 4', delete: 'M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7M14 10v7',
  view: 'M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12ZM12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6',
  save: 'M4 3h13l4 4v14H3V3h1ZM7 3v6h9V3M7 21v-8h10v8', close: 'm6 6 12 12M6 18 18 6',
  back: 'm14 5-7 7 7 7M7 12h14', next: 'm10 5 7 7-7 7M3 12h14',
  settings: 'M4 6h16M4 12h16M4 18h16M8 3v6M16 9v6M10 15v6', check: 'm4 12 5 5L20 6',
  print: 'M7 8V3h10v5M7 17H3V8h18v9h-4M7 14h10v7H7v-7ZM17 11h1',
  link: 'm10 14 4-4M8 16l-1 1a4 4 0 0 1-6-6l5-5a4 4 0 0 1 6 0M16 8l1-1a4 4 0 0 1 6 6l-5 5a4 4 0 0 1-6 0',
  filter: 'M3 4h18l-7 8v7l-4 2v-9L3 4Z', menu: 'M4 6h16M4 12h16M4 18h16',
  key: 'M14 4a5 5 0 1 0 0 10 5 5 0 0 0 0-10ZM10 13l-7 7M3 20v-4M6 17h4',
}
const labels = new Map<string, { label: string; icon: Icon }>()
function register(label: string, icon: Icon, originals: string[]) {
  for (const original of [label, ...originals]) labels.set(original, { label, icon })
}
register('新增', 'add', ['新增规则版本', '创建案件', '创建草稿账单', '创建', '新增支付渠道', '创建成员', '创建运营商', '创建工单', '新建草稿', '新建差异案件', '创建账单', '新建补给申请', '配置新机型'])
register('案件', 'add', ['新建差异案件', '创建案件'])
register('账单', 'add', ['创建账单', '创建草稿账单'])
register('注册', 'add', ['注册设备', '登记设备'])
register('刷新', 'refresh', ['刷新数据', '刷新状态', '刷新概览', '刷新分析', '刷新照片'])
register('编辑', 'edit', ['编辑设备', '编辑设置', '编辑时序'])
register('删除', 'delete', ['确认删除', '删除设备', '确认删除设备'])
register('查看', 'view', ['查看服务历史', '查看详情', '查看工单', '查看 / 记录耗材', 'View payload'])
register('保存', 'save', ['保存 revision', '保存价格方案', '保存全部设置', '保存设备', '保存配置', '保存设置', '保存草稿', '保存位置', '保存打印设置', '保存库存调整', '保存容量配置', '保存时序策略'])
register('取消', 'close', [])
register('关闭', 'close', ['关闭导航'])
register('返回', 'back', ['返回设备', '← 返回设备', '返回订单', '返回编辑', '返回草稿'])
register('上页', 'back', ['上一页', 'Previous', '较新通知'])
register('下页', 'next', ['下一页', 'Next', '较早通知'])
register('设置', 'settings', ['打印设置', '结算规则'])
register('检查', 'view', ['状态检查'])
register('亮码', 'view', ['现场二维码'])
register('打印', 'print', ['打印二维码'])
register('重启', 'refresh', ['重启应用'])
register('凭据', 'key', ['在安全窗口获取凭据'])
register('预览', 'view', ['预览影响'])
register('查询', 'view', [])
register('筛选', 'filter', ['应用筛选'])
register('重置', 'refresh', [])
register('生成', 'key', ['生成客户访问码'])
register('退款', 'back', ['申请退款'])
register('异常', 'back', ['申请异常退款'])
register('审核', 'check', ['审核退款'])
register('补打', 'print', ['申请补偿打印'])
register('绑定', 'link', ['批准并绑定'])
register('关联', 'link', ['关联维修工单', '关联工单'])
register('调整', 'edit', ['调整库存'])
register('盘点', 'edit', ['记录盘点'])
register('更换', 'refresh', ['更换并扣减库存'])
register('冻结', 'check', ['冻结并待收款'])
register('收款', 'check', ['记录收款', '确认收款'])
register('复核', 'check', ['复核收款'])
register('驳回', 'close', ['驳回凭证'])
register('提交', 'check', ['提交收款凭证', '提交申请', '已提交'])
register('备注', 'edit', ['添加备注'])
register('静默', 'close', ['确认静默'])
register('确认', 'check', ['确认修改', '确认更新', '确认发布'])
register('发布', 'check', ['发布配置'])
register('已读', 'check', ['标记已读'])
register('导航', 'menu', ['打开导航'])
register('退出', 'back', ['退出登录'])
register('完成', 'check', ['已解决'])
register('停用', 'close', ['停用设备'])
register('恢复', 'refresh', ['恢复设备'])
register('激活', 'check', ['激活设备'])
register('位置', 'edit', ['变更位置'])
register('同步', 'refresh', ['同步证据'])
register('保修', 'edit', ['更新保修记录'])
register('交付', 'check', ['记录交付'])
register('隐藏', 'close', ['隐藏 Token'])
register('下载', 'back', [])
register('导出', 'back', [])
register('登录', 'next', [])
register('拒绝', 'close', [])
register('标记', 'check', [])
register('下发', 'next', [])
register('发送', 'next', [])
register('处理', 'refresh', [])
register('重试', 'refresh', [])

export const ActionButton = forwardRef<HTMLButtonElement, ButtonHTMLAttributes<HTMLButtonElement>>(function ActionButton({ children, title, className, ...props }, ref) {
  const original = typeof children === 'string' ? children.trim() : ''
  if (original === '×') return <button {...props} className={`${className ?? ''} icon-button`.trim()} ref={ref} title={title} aria-label={props['aria-label'] ?? '关闭'}>
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" aria-hidden="true" focusable="false"><path d={paths.close} /></svg>
  </button>
  const pending = /中[…。.]?$/.test(original)
  const action = labels.get(original) ?? (pending ? labels.get(original.replace(/中[…。.]?$/, '')) : undefined)
  if (!action) return <button {...props} className={className} title={title} ref={ref}>{children}</button>
  const accessibleName = props['aria-label'] ?? original
  const label = accessibleName.includes(action.label) ? accessibleName : `${action.label}：${accessibleName}`
  return <button {...props} className={className} ref={ref} title={title ?? original} aria-label={label} aria-busy={props['aria-busy'] ?? (pending || undefined)}>
    <span className="action-button-content"><span>{action.label}</span><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false"><path d={paths[action.icon]} /></svg></span>
  </button>
})
